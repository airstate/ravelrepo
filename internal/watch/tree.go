// Package watch is rav watch: it reruns tasks when their inputs change and
// starts, keeps or restarts persistent tasks by their configuration. Only
// tasks in the task graph ever run; that is the point of the tool.
package watch

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/social-square/ravel/internal/config"
	"github.com/social-square/ravel/internal/graph"
	"github.com/social-square/ravel/internal/inputs"
	"github.com/social-square/ravel/internal/watch/backend"
	"github.com/social-square/ravel/internal/workspace"
)

// configFiles at the workspace root reload the task graph when they change.
var configFiles = map[string]bool{config.FileName: true, workspace.ManifestFile: true, "package.json": true}

// tree knows which directories are watched and which package owns them.
type tree struct {
	root     string
	backend  backend.Backend
	packages []*workspace.Package       // packages of the graph, longest Dir first
	ignored  map[string]map[string]bool // package dir -> ignored dir rels from its last walk
	watched  map[string]uint64          // absolute watched directory -> its inode
}

func newTree(root string, watcher backend.Backend) *tree {
	return &tree{root: root, backend: watcher, ignored: map[string]map[string]bool{}, watched: map[string]uint64{}}
}

// watch adds watches for the root (config files) and every non-ignored
// directory of the graph's packages. It never walks node_modules, .git or
// a nested checkout, so another worktree's edits never wake this watch.
func (t *tree) watch(g *graph.Graph) error {
	seen := map[string]bool{}
	t.packages = nil
	for _, node := range g.Nodes {
		if !seen[node.Package.Dir] {
			seen[node.Package.Dir] = true
			t.packages = append(t.packages, node.Package)
		}
	}
	slices.SortFunc(t.packages, func(a, b *workspace.Package) int { return len(b.Dir) - len(a.Dir) })
	if err := t.backend.Add(t.root); err != nil {
		return err
	}
	for _, pkg := range t.packages {
		if _, err := t.rescan(pkg); err != nil {
			return err
		}
	}
	return nil
}

// rescan walks a package, adds a watch for each directory, and returns
// every input file found (a new directory's files must be treated as
// changed: their own events may never come). It walks again until a walk
// adds no watch: anything created during a walk is then either listed or
// inside a directory that was already watched, which reports it.
func (t *tree) rescan(pkg *workspace.Package) ([]string, error) {
	var listing *inputs.Listing
	for added := true; added; {
		var err error
		if listing, err = inputs.Walk(t.root, pkg.Dir); err != nil {
			return nil, err
		}
		if added, err = t.addWatches(pkg, listing); err != nil {
			return nil, err
		}
	}
	ignored := map[string]bool{}
	for _, rel := range listing.IgnoredDirs {
		ignored[rel] = true
	}
	t.ignored[pkg.Dir] = ignored
	rels := make([]string, 0, len(listing.Files))
	for _, file := range listing.Files {
		rels = append(rels, file.Rel)
	}
	return rels, nil
}

// change is what one event means.
type change struct {
	config bool
	pkg    *workspace.Package
	rels   []string // package-relative paths that changed
}

// classify maps an event path to a change. A new directory is detected by
// lstat, never by the event's kind (the Docker Desktop mount drops the
// directory bit); it gets watches and its files count as changed.
func (t *tree) classify(eventPath string) (change, bool) {
	rel, err := filepath.Rel(t.root, eventPath)
	if err != nil || strings.HasPrefix(rel, "..") {
		return change{}, false
	}
	rel = filepath.ToSlash(rel)
	if configFiles[rel] {
		return change{config: true}, true
	}
	pkg := t.owner(rel)
	if pkg == nil {
		return change{}, false
	}
	pkgRel := strings.TrimPrefix(strings.TrimPrefix(rel, pkg.Dir), "/")
	if pkgRel == "package.json" {
		return change{config: true}, true
	}
	if t.ignored[pkg.Dir][pkgRel] || underIgnored(pkgRel, t.ignored[pkg.Dir]) {
		return change{}, false
	}
	if _, statErr := inputs.StatPath(eventPath, false); statErr != nil {
		if _, known := t.watched[eventPath]; known {
			t.forget(eventPath) // deleted; a directory created here later is new
		}
	}
	if info, err := os.Lstat(eventPath); err == nil && info.IsDir() {
		// Never trust that a watched directory is the one still there: a
		// directory deleted and created again before this event is handled
		// often gets the freed inode number back (ext4, overlayfs), while
		// its kernel watch died with the old one. Re-watch and rescan.
		if _, known := t.watched[eventPath]; known {
			t.forget(eventPath)
		}
		files, err := t.rescan(pkg)
		if err != nil || t.ignored[pkg.Dir][pkgRel] {
			return change{}, false
		}
		inside := slices.DeleteFunc(files, func(file string) bool { return !strings.HasPrefix(file, pkgRel+"/") })
		return change{pkg: pkg, rels: append(inside, pkgRel)}, true
	}
	return change{pkg: pkg, rels: []string{pkgRel}}, true
}

// addWatches watches every listed directory not yet watched under its
// current inode. A directory that was deleted and created again lost its
// kernel watch with the old inode, so it is watched anew.
func (t *tree) addWatches(pkg *workspace.Package, listing *inputs.Listing) (bool, error) {
	added := false
	for _, dir := range listing.Dirs {
		absolute := filepath.Join(t.root, filepath.FromSlash(pkg.Dir), filepath.FromSlash(dir.Rel))
		inode, known := t.watched[absolute]
		if known && inode == dir.Stat.Inode {
			continue
		}
		if known {
			t.forget(absolute)
		}
		if err := t.backend.Add(absolute); err != nil {
			return false, err
		}
		t.watched[absolute], added = dir.Stat.Inode, true
	}
	return added, nil
}

// forget drops a directory that is gone, and every watched one under it.
// The kernel already dropped their watches; the error from Remove says so.
func (t *tree) forget(dir string) {
	for watched := range t.watched {
		if watched == dir || strings.HasPrefix(watched, dir+"/") {
			_ = t.backend.Remove(watched)
			delete(t.watched, watched)
		}
	}
}

func (t *tree) owner(rel string) *workspace.Package {
	for _, pkg := range t.packages {
		if rel == pkg.Dir || strings.HasPrefix(rel, pkg.Dir+"/") {
			return pkg
		}
	}
	return nil
}

func underIgnored(rel string, ignored map[string]bool) bool {
	for dir := path.Dir(rel); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if ignored[dir] {
			return true
		}
	}
	return false
}

// touches reports whether a changed package-relative path is an input of a
// task. $DEFAULT$ is approximated by "anything not under an output root";
// a path that is in fact ignored only costs a hash-path check that finds
// nothing changed.
func touches(def config.Task, rel string) bool {
	for _, glob := range def.Outputs {
		if root, err := config.OutputRoot(strings.TrimPrefix(glob, "!")); err == nil && (rel == root || strings.HasPrefix(rel, root+"/")) {
			return false
		}
	}
	matched := false
	for _, glob := range def.InputsOrDefault() {
		negated, isNegated := strings.CutPrefix(glob, "!")
		switch {
		case isNegated:
			if ok, _ := doublestar.Match(negated, rel); ok {
				return false
			}
		case glob == config.DefaultInput:
			matched = true
		default:
			if ok, _ := doublestar.Match(glob, rel); ok {
				matched = true
			}
		}
	}
	return matched
}
