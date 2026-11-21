// Package fixture builds throwaway workspaces for tests.
package fixture

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Package describes one package in a fixture workspace.
type Package struct {
	Name     string
	Dir      string
	Scripts  map[string]string
	Deps     []string // written as "workspace:*" dependencies
	DevDeps  []string // written as "workspace:*" devDependencies
	Internal bool     // "ravel": {"internal": true}
	Files    map[string]string
}

// Workspace describes a fixture workspace.
type Workspace struct {
	Globs    []string // pnpm-workspace.yaml packages; default apps/* and packages/*
	Config   string   // ravel.json; default {"tasks": {}}
	Packages []Package
	Files    map[string]string // extra files relative to the root
}

// Write creates the workspace under a new temp directory and returns its
// root.
func Write(t testing.TB, workspace Workspace) string {
	t.Helper()
	root := t.TempDir()
	WriteAt(t, root, workspace)
	return root
}

// WriteAt creates the workspace under root.
func WriteAt(t testing.TB, root string, workspace Workspace) {
	t.Helper()
	globs := workspace.Globs
	if len(globs) == 0 {
		globs = []string{"apps/*", "packages/*"}
	}
	var manifest strings.Builder
	manifest.WriteString("packages:\n")
	for _, glob := range globs {
		manifest.WriteString("    - '" + glob + "'\n")
	}
	File(t, root, "pnpm-workspace.yaml", manifest.String())
	configText := workspace.Config
	if configText == "" {
		configText = `{"tasks": {}}`
	}
	File(t, root, "ravel.json", configText)
	File(t, root, "package.json", `{"name": "root", "private": true}`)
	for _, pkg := range workspace.Packages {
		writePackage(t, root, pkg)
	}
	for name, content := range workspace.Files {
		File(t, root, name, content)
	}
	// A run started in the tick the files were written in would see them as
	// racy and take the hash path; tests expect the stat path.
	NextClockTick(t, root)
}

// NextClockTick waits until the file system's clock has moved past now.
func NextClockTick(t testing.TB, dir string) {
	t.Helper()
	probe := filepath.Join(dir, ".clock-probe")
	if err := os.WriteFile(probe, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(probe)
	if err != nil {
		t.Fatal(err)
	}
	AfterClockTick(t, dir, info.ModTime().UnixNano())
}

func writePackage(t testing.TB, root string, pkg Package) {
	t.Helper()
	manifest := map[string]any{"name": pkg.Name, "version": "0.0.0", "private": true}
	if len(pkg.Scripts) > 0 {
		manifest["scripts"] = pkg.Scripts
	}
	if len(pkg.Deps) > 0 {
		manifest["dependencies"] = workspaceRefs(pkg.Deps)
	}
	if len(pkg.DevDeps) > 0 {
		manifest["devDependencies"] = workspaceRefs(pkg.DevDeps)
	}
	if pkg.Internal {
		manifest["ravel"] = map[string]bool{"internal": true}
	}
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	File(t, root, filepath.Join(pkg.Dir, "package.json"), string(encoded))
	for name, content := range pkg.Files {
		File(t, root, filepath.Join(pkg.Dir, name), content)
	}
}

func workspaceRefs(names []string) map[string]string {
	refs := map[string]string{}
	for _, name := range names {
		refs[name] = "workspace:*"
	}
	return refs
}

// File writes content to root/name, creating directories.
func File(t testing.TB, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Script returns a package.json script map from "name=command" pairs.
func Script(pairs ...string) map[string]string {
	scripts := map[string]string{}
	for _, pair := range pairs {
		name, command, _ := strings.Cut(pair, "=")
		scripts[name] = command
	}
	return scripts
}

// AfterClockTick waits until the file system's clock, as stamped on a probe
// file in dir, is past afterNs. Linux stamps files from a coarse clock (one
// tick is a few ms), so two writes in one tick get equal times.
func AfterClockTick(t testing.TB, dir string, afterNs int64) {
	t.Helper()
	probe := filepath.Join(dir, ".clock-probe")
	defer os.Remove(probe)
	for range 1000 {
		if err := os.WriteFile(probe, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(probe)
		if err != nil {
			t.Fatal(err)
		}
		if info.ModTime().UnixNano() > afterNs {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the file system clock did not advance")
}
