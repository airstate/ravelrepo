package runner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/fixture"
)

const sameRunEditConfig = `{"tasks": {
	"gen": {"inputs": ["trigger.txt"]},
	"build": {"dependsOn": ["gen"], "outputs": ["dist/**"]}
}}`

func sameRunEditBox(t *testing.T, cacheDir, flag string) sandbox {
	box := sandbox{root: t.TempDir(), cacheDir: cacheDir, counters: t.TempDir()}
	gen := "if [ -f " + flag + " ]; then printf 'NEW-CONTENT\\n' > src/a.txt; fi"
	build := "mkdir -p dist && cat src/a.txt > dist/out.txt"
	fixture.WriteAt(t, box.root, fixture.Workspace{Config: sameRunEditConfig,
		Packages: []fixture.Package{{Name: "@x/lib", Dir: "packages/lib",
			Scripts: map[string]string{"gen": gen, "build": build},
			Files:   map[string]string{"src/a.txt": "old\n", "trigger.txt": "1\n"}}},
		Files: map[string]string{".gitignore": "dist/\n.ravel/\n"}})
	return box
}

// An input edited after the package's walk but before a task hashes it
// (here by a task of the same package that ran first) must be hashed as it
// is now, or its outputs land in the cache under the old content's key.
func TestAnEditAfterTheWalkIsHashedAsItIsNow(t *testing.T) {
	shared := t.TempDir()
	flag := filepath.Join(t.TempDir(), "flag")
	box := sameRunEditBox(t, shared, flag)
	box.run(t, []string{"build"}, nil, Options{})
	require.NoError(t, os.WriteFile(flag, nil, 0o644)) // gen now rewrites src/a.txt
	fixture.File(t, box.root, "packages/lib/trigger.txt", "2\n")
	box.run(t, []string{"build"}, nil, Options{})
	require.NoError(t, os.Remove(flag))

	other := sameRunEditBox(t, shared, flag) // the old src/a.txt
	fixture.File(t, other.root, "packages/lib/trigger.txt", "2\n")
	results, _ := other.run(t, []string{"build"}, nil, Options{})
	out, err := os.ReadFile(filepath.Join(other.root, "packages/lib/dist/out.txt"))
	require.NoError(t, err)
	assert.Equal(t, "old\n", string(out), "another checkout never restores outputs built from different content")
	assert.NotEqual(t, OutcomeRestored, results["@x/lib#build"].Outcome)

	fixture.File(t, box.root, "packages/lib/src/a.txt", "old\n")
	box.run(t, []string{"build"}, nil, Options{})
	out, err = os.ReadFile(filepath.Join(box.root, "packages/lib/dist/out.txt"))
	require.NoError(t, err)
	assert.Equal(t, "old\n", string(out), "a revert rebuilds")
}
