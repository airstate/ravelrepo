package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/social-square/ravel/internal/output"
)

var (
	styleMuted  = output.StyleMuted
	styleError  = output.StyleError
	styleStrong = output.StyleStrong
	styleWarn   = output.StyleWarning
)

// cacheDirFor finds the shared cache: RAVEL_CACHE_DIR, else cache.dir from
// ravel.json (relative to the main checkout), else <main>/.ravel-cache.
func cacheDirFor(root, configured string) string {
	if fromEnv := os.Getenv("RAVEL_CACHE_DIR"); fromEnv != "" {
		return fromEnv
	}
	main := mainCheckout(root)
	if configured != "" {
		if filepath.IsAbs(configured) {
			return configured
		}
		return filepath.Join(main, configured)
	}
	return filepath.Join(main, ".ravel-cache")
}

// mainCheckout is the main worktree of root's repository. git finds it
// where git works (a raw host); in a container, git cannot open a worktree,
// so compose sets RAVEL_CACHE_DIR instead and this falls back to root.
func mainCheckout(root string) string {
	command := exec.Command("git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	command.Dir = root
	out, err := command.Output()
	if err != nil {
		return root
	}
	common := strings.TrimSpace(string(out))
	if filepath.Base(common) != ".git" {
		return root
	}
	return filepath.Dir(common)
}
