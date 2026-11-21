package inputs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/fixture"
)

func rels(files []File) []string {
	names := make([]string, 0, len(files))
	for _, file := range files {
		names = append(names, file.Rel)
	}
	return names
}

func tree(t *testing.T) string {
	root := t.TempDir()
	files := map[string]string{
		".gitignore":                          "dist/\ntmp/\n.env*\n!.env.example\n*.log\n",
		"apps/core/.gitignore":                "generated/\n!generated/keep.ts\n",
		"apps/core/package.json":              "{}",
		"apps/core/src/a.ts":                  "a",
		"apps/core/src/b_test.go":             "b",
		"apps/core/src/deep/c.ts":             "c",
		"apps/core/dist/out.js":               "built",
		"apps/core/tmp/bin":                   "binary",
		"apps/core/tmp/cache/x.json":          "cache",
		"apps/core/.env":                      "SECRET=1",
		"apps/core/.env.example":              "SECRET=",
		"apps/core/debug.log":                 "log",
		"apps/core/generated/skip.ts":         "skip",
		"apps/core/node_modules/dep/index.js": "dep",
		"apps/core/nested-worktree/.git":      "gitdir: elsewhere",
		"apps/core/nested-worktree/file.ts":   "other checkout",
		"apps/core/excluded-by-info.txt":      "x",
		".git/info/exclude":                   "excluded-by-info.txt\n",
		"shared/lib.ts":                       "shared",
	}
	for name, content := range files {
		fixture.File(t, root, name, content)
	}
	return root
}

func TestWalkHonoursIgnoreRulesAndSkips(t *testing.T) {
	root := tree(t)
	listing, err := Walk(root, "apps/core")
	require.NoError(t, err)

	assert.Equal(t, []string{".env.example", ".gitignore", "package.json", "src/a.ts", "src/b_test.go", "src/deep/c.ts"}, rels(listing.Files))
	assert.ElementsMatch(t, []string{".env", "debug.log", "excluded-by-info.txt"}, rels(listing.IgnoredFiles))
	assert.ElementsMatch(t, []string{"dist", "generated", "tmp"}, listing.IgnoredDirs)
	dirRels := []string{}
	for _, dir := range listing.Dirs {
		dirRels = append(dirRels, dir.Rel)
	}
	assert.Equal(t, []string{"", "src", "src/deep"}, dirRels, "node_modules and the nested checkout are never walked")
}

func TestSelectDefaultRemovesOutputsAndNegations(t *testing.T) {
	root := tree(t)
	listing, err := Walk(root, "apps/core")
	require.NoError(t, err)

	selection, err := Select(root, "apps/core", listing, []string{DefaultInput, "!**/*_test.go"}, []string{"src/deep/**"})
	require.NoError(t, err)
	assert.Equal(t, []string{".env.example", ".gitignore", "package.json", "src/a.ts"}, rels(selection.Files))
}

func TestExplicitGlobsReachIgnoredFilesOnlyByLiteralPrefix(t *testing.T) {
	root := tree(t)
	listing, err := Walk(root, "apps/core")
	require.NoError(t, err)

	env, err := Select(root, "apps/core", listing, []string{".env*"}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{".env", ".env.example"}, rels(env.Files), "an explicit glob finds a gitignored .env")

	anywhere, err := Select(root, "apps/core", listing, []string{"**/*.json"}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"package.json"}, rels(anywhere.Files), "**/*.json does not enter the ignored tmp/")

	named, err := Select(root, "apps/core", listing, []string{"tmp/cache/*.json"}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"tmp/cache/x.json"}, rels(named.Files), "a glob that names tmp/ enters it")
}

func TestSymlinks(t *testing.T) {
	root := tree(t)
	core := filepath.Join(root, "apps", "core")
	require.NoError(t, os.Symlink("src/a.ts", filepath.Join(core, "link-to-file.ts")))
	require.NoError(t, os.Symlink("../../shared", filepath.Join(core, "link-to-dir")))
	require.NoError(t, os.Symlink("..", filepath.Join(core, "src", "loop")))
	outside := t.TempDir()
	fixture.File(t, outside, "secret.ts", "outside")
	require.NoError(t, os.Symlink(filepath.Join(outside, "secret.ts"), filepath.Join(core, "link-outside.ts")))
	require.NoError(t, os.Symlink("does-not-exist", filepath.Join(core, "broken.ts")))

	listing, err := Walk(root, "apps/core")
	require.NoError(t, err)
	byRel := map[string]File{}
	for _, file := range listing.Files {
		byRel[file.Rel] = file
	}

	assert.Contains(t, byRel, "link-to-file.ts")
	assert.Empty(t, byRel["link-to-file.ts"].LinkTarget, "an in-repo file link is hashed by content")
	assert.Contains(t, byRel, "link-to-dir/lib.ts", "an in-repo directory link is followed")
	assert.Equal(t, filepath.Join(outside, "secret.ts"), byRel["link-outside.ts"].LinkTarget, "an outside link is hashed by target")
	assert.Equal(t, "does-not-exist", byRel["broken.ts"].LinkTarget)
	for rel := range byRel {
		assert.NotContains(t, rel, "loop/src", "a symlink cycle is walked once")
	}
}

func TestDeletingAFileMovesItsDirectory(t *testing.T) {
	root := tree(t)
	find := func(listing *Listing, rel string) Dir {
		for _, dir := range listing.Dirs {
			if dir.Rel == rel {
				return dir
			}
		}
		t.Fatalf("no dir %q", rel)
		return Dir{}
	}
	before, err := Walk(root, "apps/core")
	require.NoError(t, err)
	fixture.AfterClockTick(t, root, find(before, "src/deep").Stat.ChangedNs())
	require.NoError(t, os.Remove(filepath.Join(root, "apps", "core", "src", "deep", "c.ts")))
	after, err := Walk(root, "apps/core")
	require.NoError(t, err)

	assert.Greater(t, find(after, "src/deep").Stat.ChangedNs(), find(before, "src/deep").Stat.ChangedNs()-1)
	assert.NotEqual(t, find(before, "src/deep").Stat, find(after, "src/deep").Stat)
}

func TestLiteralPrefix(t *testing.T) {
	cases := map[string]string{
		".env*":            "",
		"**/*.go":          "",
		"tmp/cache/*.json": "tmp/cache",
		"src/**":           "src",
		"go.mod":           "",
	}
	for glob, prefix := range cases {
		assert.Equal(t, prefix, literalPrefix(glob), glob)
	}
}

// A directory reachable under two names is listed under both, every time:
// a glob through either name must see its files.
func TestADirectoryBehindASymlinkIsListedUnderBothNames(t *testing.T) {
	root := t.TempDir()
	fixture.File(t, root, "pnpm-workspace.yaml", "packages: ['apps/*']\n")
	fixture.File(t, root, "apps/app/src/main.ts", "x")
	require.NoError(t, os.Symlink("src", filepath.Join(root, "apps/app/alias")))
	for range 50 {
		listing, err := Walk(root, "apps/app")
		require.NoError(t, err)
		rels := []string{}
		for _, file := range listing.Files {
			rels = append(rels, file.Rel)
		}
		require.Contains(t, rels, "src/main.ts")
		require.Contains(t, rels, "alias/main.ts")
	}
}
