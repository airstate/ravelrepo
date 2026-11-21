package cache

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/social-square/ravel/internal/config"
)

// MatchOutputs lists the package-relative files (and symlinks) that a task's
// output globs match now. Negated globs are applied after the positive ones.
func MatchOutputs(packageDir string, globs []string) ([]string, error) {
	positive, negative := []string{}, []string{}
	roots := map[string]bool{}
	for _, glob := range globs {
		if pattern, negated := strings.CutPrefix(glob, "!"); negated {
			negative = append(negative, pattern)
			continue
		}
		positive = append(positive, glob)
		root, err := config.OutputRoot(glob)
		if err != nil {
			return nil, err
		}
		roots[root] = true
	}
	matched := map[string]bool{}
	for root := range roots {
		err := filepath.WalkDir(filepath.Join(packageDir, root), func(absolute string, entry fs.DirEntry, err error) error {
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			if entry.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(packageDir, absolute)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if matchesAny(positive, rel) && !matchesAny(negative, rel) {
				matched[rel] = true
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	files := make([]string, 0, len(matched))
	for rel := range matched {
		files = append(files, rel)
	}
	slices.Sort(files)
	return files, nil
}

// OutputsPresent reports whether each positive glob matches at least one
// file after the negations, and returns the first glob that matched nothing.
// Each walk stops at its first match, so a large dist/ is never scanned.
func OutputsPresent(packageDir string, globs []string) (bool, string, error) {
	negative := []string{}
	for _, glob := range globs {
		if pattern, negated := strings.CutPrefix(glob, "!"); negated {
			negative = append(negative, pattern)
		}
	}
	for _, glob := range globs {
		if strings.HasPrefix(glob, "!") {
			continue
		}
		root, err := config.OutputRoot(glob)
		if err != nil {
			return false, "", err
		}
		found := false
		err = filepath.WalkDir(filepath.Join(packageDir, root), func(absolute string, entry fs.DirEntry, err error) error {
			if err != nil {
				if os.IsNotExist(err) {
					return fs.SkipAll
				}
				return err
			}
			if entry.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(packageDir, absolute)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if matchesOne(glob, rel) && !matchesAny(negative, rel) {
				found = true
				return fs.SkipAll
			}
			return nil
		})
		if err != nil {
			return false, "", err
		}
		if !found {
			return false, glob, nil
		}
	}
	return true, "", nil
}

func matchesAny(globs []string, rel string) bool {
	return slices.ContainsFunc(globs, func(glob string) bool { return matchesOne(glob, rel) })
}

func matchesOne(glob, rel string) bool {
	matched, _ := doublestar.Match(glob, rel)
	if matched {
		return true
	}
	// "out" names a file or a whole directory, as "out/**" would.
	return !strings.ContainsAny(glob, "*?[{") && strings.HasPrefix(rel, path.Clean(glob)+"/")
}
