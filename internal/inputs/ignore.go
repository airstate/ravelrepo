package inputs

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
)

// alwaysSkipped are directory names never walked, whatever .gitignore says.
var alwaysSkipped = map[string]bool{"node_modules": true, ".git": true}

// readIgnoreFile parses one gitignore-format file. domain is the directory
// that holds it, as path segments from the workspace root.
func readIgnoreFile(path string, domain []string) []gitignore.Pattern {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	patterns := []gitignore.Pattern{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), " \t\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		patterns = append(patterns, gitignore.ParsePattern(line, domain))
	}
	return patterns
}

// excludePatterns reads .git/info/exclude when it is readable. In a worktree,
// .git is a file naming a git directory that may only exist on the host, so
// a missing file is not an error.
func excludePatterns(root string) []gitignore.Pattern {
	patterns := []gitignore.Pattern{}
	for _, gitDir := range gitDirs(root) {
		patterns = append(patterns, readIgnoreFile(filepath.Join(gitDir, "info", "exclude"), nil)...)
	}
	return patterns
}

func gitDirs(root string) []string {
	dotGit := filepath.Join(root, ".git")
	info, err := os.Stat(dotGit)
	if err != nil {
		return nil
	}
	if info.IsDir() {
		return []string{dotGit}
	}
	content, err := os.ReadFile(dotGit)
	if err != nil {
		return nil
	}
	gitDir, ok := strings.CutPrefix(strings.TrimSpace(string(content)), "gitdir:")
	if !ok {
		return nil
	}
	gitDir = strings.TrimSpace(gitDir)
	dirs := []string{gitDir}
	if common, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
		dirs = append(dirs, filepath.Join(gitDir, strings.TrimSpace(string(common))))
	}
	return dirs
}

// ancestorPatterns loads every .gitignore from the root down to, but not
// including, the package directory.
func ancestorPatterns(root string, packageSegments []string) []gitignore.Pattern {
	patterns := excludePatterns(root)
	for depth := range packageSegments {
		domain := packageSegments[:depth]
		directory := filepath.Join(append([]string{root}, domain...)...)
		patterns = append(patterns, readIgnoreFile(filepath.Join(directory, ".gitignore"), domain)...)
	}
	return patterns
}

func segments(slashPath string) []string {
	if slashPath == "" || slashPath == "." {
		return nil
	}
	return strings.Split(slashPath, "/")
}
