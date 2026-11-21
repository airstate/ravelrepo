package inputs

import (
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// DefaultInput selects every file that is not ignored.
const DefaultInput = "$DEFAULT$"

// Selection is the set of input files for one task.
type Selection struct {
	Files []File // sorted by Rel, unique
	Dirs  []Dir  // the directories whose change can add or remove an input
}

// Select applies a task's input globs to a package listing. Declared output
// globs are always removed from the inputs, so a build never triggers
// itself. An explicit glob may match ignored files, and it enters an ignored
// directory only when its literal prefix names that directory: ".env*"
// finds a gitignored .env, but "**/*.go" never enters a gitignored tmp/.
func Select(root, packageDir string, listing *Listing, inputs, outputs []string) (Selection, error) {
	chosen := map[string]File{}
	dirs := slices.Clone(listing.Dirs)
	for _, glob := range inputs {
		if strings.HasPrefix(glob, "!") {
			continue
		}
		if glob == DefaultInput {
			for _, file := range listing.Files {
				chosen[file.Rel] = file
			}
			continue
		}
		candidates, extraDirs, err := explicitCandidates(root, packageDir, listing, glob)
		if err != nil {
			return Selection{}, err
		}
		dirs = append(dirs, extraDirs...)
		for _, file := range candidates {
			if matched, _ := doublestar.Match(glob, file.Rel); matched {
				chosen[file.Rel] = file
			}
		}
	}
	removals := []string{}
	for _, glob := range inputs {
		if negated, ok := strings.CutPrefix(glob, "!"); ok {
			removals = append(removals, negated)
		}
	}
	for _, glob := range outputs {
		if !strings.HasPrefix(glob, "!") {
			removals = append(removals, glob)
		}
	}
	files := make([]File, 0, len(chosen))
	for rel, file := range chosen {
		if !matchesAny(removals, rel) {
			files = append(files, file)
		}
	}
	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.Rel, b.Rel) })
	return Selection{Files: files, Dirs: dirs}, nil
}

func explicitCandidates(root, packageDir string, listing *Listing, glob string) ([]File, []Dir, error) {
	candidates := slices.Concat(listing.Files, listing.IgnoredFiles)
	extraDirs := []Dir{}
	prefix := literalPrefix(glob)
	for _, ignoredDir := range listing.IgnoredDirs {
		if prefix != ignoredDir && !strings.HasPrefix(prefix, ignoredDir+"/") {
			continue
		}
		sub, err := walkFrom(root, packageDir, ignoredDir, true)
		if err != nil {
			return nil, nil, err
		}
		candidates = append(candidates, sub.Files...)
		extraDirs = append(extraDirs, sub.Dirs...)
	}
	return candidates, extraDirs, nil
}

// literalPrefix is the leading directory part of a glob with no pattern
// characters: "tmp/cache/*.json" gives "tmp/cache", ".env*" gives "".
func literalPrefix(glob string) string {
	parts := strings.Split(glob, "/")
	literal := []string{}
	for _, part := range parts[:len(parts)-1] {
		if strings.ContainsAny(part, "*?[{\\") {
			break
		}
		literal = append(literal, part)
	}
	return strings.Join(literal, "/")
}

func matchesAny(globs []string, rel string) bool {
	return slices.ContainsFunc(globs, func(glob string) bool {
		matched, _ := doublestar.Match(glob, rel)
		return matched
	})
}
