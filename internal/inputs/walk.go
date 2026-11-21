package inputs

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
	"golang.org/x/sync/errgroup"
)

// File is one file found by a walk.
type File struct {
	Rel        string // relative to the package, slash-separated
	Path       string // absolute path to read content from
	Stat       Stat
	LinkTarget string // set for a symlink that is not followed; its target string is hashed instead of content
}

// Dir is one walked directory; its ctime and mtime move when an entry is
// added, removed or renamed, which is how deletions are seen.
type Dir struct {
	Rel  string
	Stat Stat
}

// Listing is everything one walk of a package found.
type Listing struct {
	Files        []File   // not ignored
	IgnoredFiles []File   // ignored files directly inside walked directories
	IgnoredDirs  []string // ignored directories that were not entered (package-relative)
	Dirs         []Dir    // every walked directory, including the package root (Rel "")
}

// WalkerLimit is how many directories are listed at once; I/O wait over a
// Docker bind mount dominates, so parallel listing pays off.
const WalkerLimit = 8

// Walk lists a package directory under root. It honours every .gitignore
// from the root down and .git/info/exclude, never enters node_modules, .git
// or a nested checkout, and follows directory symlinks that stay inside root.
func Walk(root, packageDir string) (*Listing, error) {
	return walkFrom(root, packageDir, "", false)
}

// walkFrom walks the package subtree at startRel. With noIgnore, ignore
// rules are not applied (an explicit glob reaching into an ignored
// directory); node_modules, .git and nested checkouts are still skipped.
func walkFrom(root, packageDir, startRel string, noIgnore bool) (*Listing, error) {
	packageSegments := segments(packageDir)
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		resolvedRoot = root
	}
	walker := &walker{
		root:         root,
		resolvedRoot: resolvedRoot,
		packageDir:   packageDir,
		listing:      &Listing{},
		noIgnore:     noIgnore,
	}
	walker.group.SetLimit(WalkerLimit)
	start := filepath.Join(root, filepath.FromSlash(packageDir), filepath.FromSlash(startRel))
	if _, err := StatPath(start, true); err != nil {
		return nil, err
	}
	inherited := []gitignore.Pattern{}
	if !noIgnore {
		inherited = ancestorPatterns(root, packageSegments)
	}
	walker.dir(start, startRel, inherited, nil)
	if err := walker.group.Wait(); err != nil {
		return nil, err
	}
	sortListing(walker.listing)
	return walker.listing, nil
}

type walker struct {
	root         string
	resolvedRoot string
	packageDir   string
	group        errgroup.Group
	mutex        sync.Mutex
	listing      *Listing
	noIgnore     bool
}

// dir lists one directory. Subdirectories run on the pool when a slot is
// free and inline otherwise, so recursion cannot deadlock on the limit.
func (w *walker) dir(absolute, rel string, inherited []gitignore.Pattern, ancestors [][2]uint64) {
	task := func() error {
		patterns := slices.Clip(inherited)
		if !w.noIgnore {
			patterns = append(patterns, readIgnoreFile(filepath.Join(absolute, ".gitignore"), w.domain(rel))...)
		}
		matcher := gitignore.NewMatcher(patterns)
		dirStat, err := StatPath(absolute, true)
		if err != nil {
			return nil // vanished while walking
		}
		// A directory reachable under two names (a symlink to it) is listed
		// under both, so a glob through either name sees its files; only a
		// directory inside itself, a symlink cycle, stops the walk.
		key := [2]uint64{dirStat.Device, dirStat.Inode}
		if slices.Contains(ancestors, key) {
			return nil
		}
		ancestors := append(slices.Clip(ancestors), key)
		w.record(func(listing *Listing) { listing.Dirs = append(listing.Dirs, Dir{Rel: rel, Stat: dirStat}) })
		entries, err := os.ReadDir(absolute)
		if err != nil {
			return nil
		}
		for _, entry := range entries {
			w.entry(absolute, rel, entry, matcher, patterns, ancestors)
		}
		return nil
	}
	if !w.group.TryGo(task) {
		_ = task()
	}
}

func (w *walker) entry(parent, parentRel string, entry os.DirEntry, matcher gitignore.Matcher, patterns []gitignore.Pattern, ancestors [][2]uint64) {
	name := entry.Name()
	absolute := filepath.Join(parent, name)
	rel := path.Join(parentRel, name)
	if entry.IsDir() && alwaysSkipped[name] {
		return
	}
	isDir, file, ok := w.resolve(absolute, rel, entry)
	if !ok {
		return
	}
	ignored := !w.noIgnore && matcher.Match(w.repoSegments(rel), isDir)
	switch {
	case isDir && ignored:
		w.record(func(listing *Listing) { listing.IgnoredDirs = append(listing.IgnoredDirs, rel) })
	case isDir:
		if hasOwnGitEntry(absolute) {
			return // a nested worktree or repository is another checkout
		}
		w.dir(absolute, rel, patterns, ancestors)
	case ignored:
		w.record(func(listing *Listing) { listing.IgnoredFiles = append(listing.IgnoredFiles, file) })
	default:
		w.record(func(listing *Listing) { listing.Files = append(listing.Files, file) })
	}
}

// resolve classifies an entry, following symlinks by the plan's rules.
func (w *walker) resolve(absolute, rel string, entry os.DirEntry) (isDir bool, file File, ok bool) {
	if entry.Type()&os.ModeSymlink == 0 {
		if entry.IsDir() {
			return true, File{}, true
		}
		stat, err := StatPath(absolute, false)
		return false, File{Rel: rel, Path: absolute, Stat: stat}, err == nil
	}
	linkStat, _ := StatPath(absolute, false)
	target, _ := os.Readlink(absolute)
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil || !within(w.resolvedRoot, resolved) {
		return false, File{Rel: rel, Path: absolute, Stat: linkStat, LinkTarget: target}, true
	}
	targetStat, err := StatPath(resolved, true)
	if err != nil {
		return false, File{Rel: rel, Path: absolute, Stat: linkStat, LinkTarget: target}, true
	}
	if !targetStat.Mode.IsDir() {
		return false, File{Rel: rel, Path: resolved, Stat: targetStat}, true
	}
	return true, File{}, true
}

// visit marks a directory by device and inode; false means it was seen.
func (w *walker) record(update func(*Listing)) {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	update(w.listing)
}

func (w *walker) domain(rel string) []string {
	return segments(path.Join(w.packageDir, rel))
}

func (w *walker) repoSegments(rel string) []string {
	return segments(path.Join(w.packageDir, rel))
}

func hasOwnGitEntry(directory string) bool {
	_, err := os.Lstat(filepath.Join(directory, ".git"))
	return err == nil
}

func within(resolvedRoot, candidate string) bool {
	relative, err := filepath.Rel(resolvedRoot, candidate)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, "../")
}

func sortListing(listing *Listing) {
	byRel := func(a, b File) int { return strings.Compare(a.Rel, b.Rel) }
	slices.SortFunc(listing.Files, byRel)
	slices.SortFunc(listing.IgnoredFiles, byRel)
	slices.Sort(listing.IgnoredDirs)
	slices.SortFunc(listing.Dirs, func(a, b Dir) int { return strings.Compare(a.Rel, b.Rel) })
}
