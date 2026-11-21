package runner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/fixture"
)

// contextBox is one package whose build bakes an env value, a fingerprint
// and the script into dist, with explicit inputs (so package.json, where the
// script lives, is not one of them).
func contextBox(t *testing.T, config string) sandbox {
	t.Helper()
	box := sandbox{root: t.TempDir(), counters: t.TempDir()}
	fixture.WriteAt(t, box.root, fixture.Workspace{
		Config: config,
		Files:  map[string]string{".gitignore": "dist/\n.ravel/\n", "pnpm-lock.yaml": "lockfileVersion: '9.0'\n", "fp": "go1\n"},
		Packages: []fixture.Package{{Name: "@x/lib", Dir: "packages/lib",
			Scripts: map[string]string{"build": `mkdir -p dist && echo "$API v1" > dist/out`},
			Files:   map[string]string{"src/a.txt": "a\n"}}},
	})
	return box
}

const contextConfig = `{"tasks": {"build": {"inputs": ["src/**"], "outputs": ["dist/**"], "env": ["API"], "fingerprint": ["cat fp"]}}}`

// Every non-file part of the task hash must stop a stat-skip, or a build
// that bakes it in (NEXT_PUBLIC_*, go version) ships the old value.
func TestAChangeOutsideTheInputFilesIsNeverStatSkipped(t *testing.T) {
	changes := map[string]func(t *testing.T, box sandbox){
		"env":         func(t *testing.T, _ sandbox) { t.Setenv("API", "two") },
		"fingerprint": func(t *testing.T, box sandbox) { fixture.File(t, box.root, "fp", "go2\n") },
		"workspace": func(t *testing.T, box sandbox) {
			fixture.File(t, box.root, "pnpm-lock.yaml", "lockfileVersion: '9.0'\n# bump\n")
		},
		"script": func(t *testing.T, box sandbox) {
			fixture.File(t, box.root, "packages/lib/package.json", `{"name": "@x/lib", "scripts": {"build": "mkdir -p dist && echo v2 > dist/out"}}`)
		},
		"definition": func(t *testing.T, box sandbox) {
			fixture.File(t, box.root, "ravel.json", `{"tasks": {"build": {"inputs": ["src/**"], "outputs": ["dist/**"], "env": ["API", "OTHER"], "fingerprint": ["cat fp"]}}}`)
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			t.Setenv("API", "one")
			box := contextBox(t, contextConfig)
			first, _ := box.run(t, []string{"build"}, nil, Options{})
			require.Equal(t, OutcomeRan, first["@x/lib#build"].Outcome)
			change(t, box)
			second, _ := box.run(t, []string{"build"}, nil, Options{})
			assert.Equal(t, OutcomeRan, second["@x/lib#build"].Outcome)
			assert.Equal(t, "its "+name+" changed", second["@x/lib#build"].Cause)
		})
	}
}

func TestAnUnchangedContextStillStatSkips(t *testing.T) {
	t.Setenv("API", "one")
	box := contextBox(t, contextConfig)
	box.run(t, []string{"build"}, nil, Options{})
	second, _ := box.run(t, []string{"build"}, nil, Options{})
	assert.Equal(t, OutcomeStatSkip, second["@x/lib#build"].Outcome)
}

// A cache: false dependency ran again and nothing records what it wrote,
// so its dependents run too.
func TestACacheFalseDependencyAlwaysRerunsItsDependents(t *testing.T) {
	box := sandbox{root: t.TempDir(), counters: t.TempDir()}
	fixture.WriteAt(t, box.root, fixture.Workspace{
		Config: `{"tasks": {"gen": {"cache": false}, "build": {"dependsOn": ["gen"], "outputs": ["dist/**"]}}}`,
		Files:  map[string]string{".gitignore": "dist/\n.ravel/\ngen.out\n"},
		Packages: []fixture.Package{{Name: "@x/lib", Dir: "packages/lib",
			Scripts: map[string]string{"gen": "cat ../../version > gen.out", "build": "mkdir -p dist && cp gen.out dist/out"},
			Files:   map[string]string{"src/a.txt": "a\n"}}},
	})
	fixture.File(t, box.root, "version", "v1\n")
	box.run(t, []string{"build"}, nil, Options{})
	fixture.File(t, box.root, "version", "v2\n")
	results, _ := box.run(t, []string{"build"}, nil, Options{})
	assert.Equal(t, OutcomeRan, results["@x/lib#build"].Outcome)
	out, err := os.ReadFile(filepath.Join(box.root, "packages/lib/dist/out"))
	require.NoError(t, err)
	assert.Equal(t, "v2\n", string(out))
}
