// Package workspace reads the pnpm workspace: its packages, their scripts and
// the dependency edges between them. It reads the files directly and never
// calls pnpm.
package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"gopkg.in/yaml.v3"

	"github.com/airstate/ravelrepo/internal/config"
	"github.com/airstate/ravelrepo/internal/diag"
)

// ManifestFile is pnpm's workspace manifest.
const ManifestFile = "pnpm-workspace.yaml"

// Package is one workspace package.
type Package struct {
	Name    string            // e.g. @acme/api
	Dir     string            // relative to the workspace root, slash-separated
	Scripts map[string]string // package.json scripts
	Deps    []string          // workspace packages it depends on, sorted
}

// Workspace is the set of packages under one root.
type Workspace struct {
	Root     string
	Packages []*Package // sorted by name
	byName   map[string]*Package
}

type packageJSON struct {
	Name                 string            `json:"name"`
	Scripts              map[string]string `json:"scripts"`
	Dependencies         map[string]string `json:"dependencies"`
	DevDependencies      map[string]string `json:"devDependencies"`
	OptionalDependencies map[string]string `json:"optionalDependencies"`
	Ravel                struct {
		Internal bool `json:"internal"`
	} `json:"ravel"`
}

// FindRoot returns the nearest directory at or above start that holds both
// pnpm-workspace.yaml and ravel.json. Worktrees nest inside the main
// checkout, so "nearest" is the current checkout's own root.
func FindRoot(start string) (string, error) {
	directory, err := filepath.Abs(start)
	if err != nil {
		return "", diag.New(diag.CodeEnvironment, "resolve %s: %v", start, err).Wrap(err)
	}
	for {
		if isFile(filepath.Join(directory, ManifestFile)) && isFile(filepath.Join(directory, config.FileName)) {
			return directory, nil
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			return "", diag.New(diag.CodeConfigNotFound, "no %s and %s above %s", ManifestFile, config.FileName, start).
				WithSuggestion("run ravel inside a pnpm workspace whose root holds a ravel.json")
		}
		directory = parent
	}
}

// Load reads the workspace rooted at root.
func Load(root string) (*Workspace, error) {
	globs, err := readGlobs(root)
	if err != nil {
		return nil, err
	}
	manifests, err := readManifests(root, globs)
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, manifest := range manifests {
		names[manifest.json.Name] = true
	}
	workspace := &Workspace{Root: root, byName: map[string]*Package{}}
	for _, manifest := range manifests {
		pkg := &Package{
			Name:    manifest.json.Name,
			Dir:     manifest.dir,
			Scripts: manifest.json.Scripts,
			Deps:    workspaceDeps(manifest.json, names),
		}
		if existing, clash := workspace.byName[pkg.Name]; clash {
			return nil, diag.New(diag.CodeWorkspace, "%s is declared by both %s and %s", pkg.Name, existing.Dir, pkg.Dir)
		}
		workspace.byName[pkg.Name] = pkg
		workspace.Packages = append(workspace.Packages, pkg)
	}
	slices.SortFunc(workspace.Packages, func(a, b *Package) int { return strings.Compare(a.Name, b.Name) })
	return workspace, nil
}

// Package returns the package with that name.
func (workspace *Workspace) Package(name string) (*Package, bool) {
	pkg, ok := workspace.byName[name]
	return pkg, ok
}

// Names returns every package name, sorted.
func (workspace *Workspace) Names() []string {
	names := make([]string, 0, len(workspace.Packages))
	for _, pkg := range workspace.Packages {
		names = append(names, pkg.Name)
	}
	return names
}

type manifest struct {
	dir  string
	json packageJSON
}

func readGlobs(root string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(root, ManifestFile))
	if err != nil {
		return nil, diag.New(diag.CodeWorkspace, "read %s: %v", ManifestFile, err).Wrap(err)
	}
	var parsed struct {
		Packages []string `yaml:"packages"`
	}
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		return nil, diag.New(diag.CodeWorkspace, "parse %s: %v", ManifestFile, err).Wrap(err)
	}
	return parsed.Packages, nil
}

func readManifests(root string, globs []string) ([]manifest, error) {
	include, exclude := []string{}, []string{}
	for _, glob := range globs {
		if negated, ok := strings.CutPrefix(glob, "!"); ok {
			exclude = append(exclude, strings.TrimSuffix(negated, "/"))
		} else {
			include = append(include, strings.TrimSuffix(glob, "/"))
		}
	}
	seen := map[string]bool{}
	manifests := []manifest{}
	for _, glob := range include {
		matches, err := doublestar.Glob(os.DirFS(root), glob+"/package.json")
		if err != nil {
			return nil, diag.New(diag.CodeWorkspace, "workspace glob %q: %v", glob, err).Wrap(err)
		}
		for _, match := range matches {
			dir := filepath.ToSlash(filepath.Dir(match))
			if seen[dir] || excluded(dir, exclude) || strings.Contains("/"+dir+"/", "/node_modules/") {
				continue
			}
			seen[dir] = true
			parsed, err := readPackageJSON(filepath.Join(root, match))
			if err != nil {
				return nil, err
			}
			if parsed.Name == "" || parsed.Ravel.Internal {
				continue
			}
			manifests = append(manifests, manifest{dir: dir, json: parsed})
		}
	}
	return manifests, nil
}

func readPackageJSON(path string) (packageJSON, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return packageJSON{}, diag.New(diag.CodeWorkspace, "read %s: %v", path, err).Wrap(err)
	}
	parsed := packageJSON{}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return packageJSON{}, diag.New(diag.CodeWorkspace, "parse %s: %v", path, err).Wrap(err)
	}
	return parsed, nil
}

func excluded(dir string, patterns []string) bool {
	return slices.ContainsFunc(patterns, func(pattern string) bool {
		matched, _ := doublestar.Match(pattern, dir)
		return matched
	})
}

func workspaceDeps(manifest packageJSON, names map[string]bool) []string {
	deps := map[string]bool{}
	for _, group := range []map[string]string{manifest.Dependencies, manifest.DevDependencies, manifest.OptionalDependencies} {
		for name := range group {
			if names[name] && name != manifest.Name {
				deps[name] = true
			}
		}
	}
	sorted := make([]string, 0, len(deps))
	for name := range deps {
		sorted = append(sorted, name)
	}
	slices.Sort(sorted)
	return sorted
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
