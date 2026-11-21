package cache

import (
	"archive/tar"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/fixture"
	"github.com/social-square/ravel/internal/hashing"
	"github.com/social-square/ravel/internal/lock"
)

var distGlobs = []string{"dist/**", "!dist/cache/**"}

func builtPackage(t *testing.T) string {
	pkg := t.TempDir()
	fixture.File(t, pkg, "dist/index.js", "export const a = 1")
	fixture.File(t, pkg, "dist/nested/b.js", "b")
	fixture.File(t, pkg, "dist/cache/skip.bin", "not an output")
	require.NoError(t, os.Chmod(filepath.Join(pkg, "dist", "index.js"), 0o755))
	require.NoError(t, os.Symlink("index.js", filepath.Join(pkg, "dist", "link.js")))
	return pkg
}

func storeBuilt(t *testing.T, cache *Cache, pkg, key string) {
	files, err := MatchOutputs(pkg, distGlobs)
	require.NoError(t, err)
	require.NoError(t, cache.Store(key, Meta{Task: "@x/core#build", BuiltIn: "main"}, pkg, files, []byte("built ok\n")))
}

func TestMatchOutputsAppliesNegations(t *testing.T) {
	files, err := MatchOutputs(builtPackage(t), distGlobs)
	require.NoError(t, err)
	assert.Equal(t, []string{"dist/index.js", "dist/link.js", "dist/nested/b.js"}, files)
}

func TestOutputsPresent(t *testing.T) {
	pkg := builtPackage(t)
	ok, missing, err := OutputsPresent(pkg, []string{"dist/**", "out/**"})
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Equal(t, "out/**", missing)

	ok, _, err = OutputsPresent(pkg, []string{"dist/cache/**", "!dist/cache/**"})
	require.NoError(t, err)
	assert.False(t, ok, "a glob whose only matches are excluded counts as missing")

	ok, _, err = OutputsPresent(pkg, distGlobs)
	require.NoError(t, err)
	assert.True(t, ok)
}

func TestStoreThenRestoreReproducesFilesModesAndLinks(t *testing.T) {
	cache := &Cache{Dir: t.TempDir()}
	source := builtPackage(t)
	storeBuilt(t, cache, source, "k1")
	require.True(t, cache.Has("k1"))

	target := t.TempDir()
	fixture.File(t, target, "dist/stale.js", "old output not in the entry")
	fixture.File(t, target, "dist/cache/keep.bin", "excluded from outputs, so untouched")
	log, meta, err := cache.Restore("k1", target, filepath.Join(t.TempDir(), "scratch"), distGlobs)
	require.NoError(t, err)

	assert.Equal(t, "built ok\n", string(log))
	assert.Equal(t, "main", meta.BuiltIn)
	content, err := os.ReadFile(filepath.Join(target, "dist", "index.js"))
	require.NoError(t, err)
	assert.Equal(t, "export const a = 1", string(content))
	info, err := os.Stat(filepath.Join(target, "dist", "index.js"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o755), info.Mode().Perm())
	link, err := os.Readlink(filepath.Join(target, "dist", "link.js"))
	require.NoError(t, err)
	assert.Equal(t, "index.js", link)
	assert.NoFileExists(t, filepath.Join(target, "dist", "stale.js"))
	assert.FileExists(t, filepath.Join(target, "dist", "cache", "keep.bin"))
}

func TestCorruptEntryIsDeleted(t *testing.T) {
	cache := &Cache{Dir: t.TempDir()}
	storeBuilt(t, cache, builtPackage(t), "k1")
	require.NoError(t, os.WriteFile(cache.archive("k1"), []byte("tampered"), 0o644))

	_, _, err := cache.Restore("k1", t.TempDir(), t.TempDir(), distGlobs)
	assert.ErrorIs(t, err, ErrCorrupt)
	assert.False(t, cache.Has("k1"))
}

func TestHostileArchiveIsRefused(t *testing.T) {
	for name, headers := range map[string][]tar.Header{
		"parent path":          {{Name: "../escape.js", Typeflag: tar.TypeReg, Mode: 0o644}},
		"absolute path":        {{Name: "/etc/escape", Typeflag: tar.TypeReg, Mode: 0o644}},
		"write through a link": {{Name: "dist/out", Typeflag: tar.TypeSymlink, Linkname: "/tmp"}, {Name: "dist/out/x", Typeflag: tar.TypeReg, Mode: 0o644}},
	} {
		t.Run(name, func(t *testing.T) {
			cache := &Cache{Dir: t.TempDir()}
			storeBuilt(t, cache, builtPackage(t), "k1")
			writeHostile(t, cache.archive("k1"), headers)
			rehash(t, cache, "k1")

			_, _, err := cache.Restore("k1", t.TempDir(), t.TempDir(), distGlobs)
			assert.ErrorIs(t, err, ErrCorrupt)
		})
	}
}

func TestConcurrentWritersLeaveOneValidEntry(t *testing.T) {
	cache := &Cache{Dir: t.TempDir()}
	source := builtPackage(t)
	var group sync.WaitGroup
	for range 6 {
		group.Go(func() { storeBuilt(t, cache, source, "k1") })
	}
	group.Wait()

	_, _, err := cache.Restore("k1", t.TempDir(), t.TempDir(), distGlobs)
	require.NoError(t, err)
	entries, err := os.ReadDir(cache.tempRoot())
	require.NoError(t, err)
	assert.Empty(t, entries, "losing writers clean up their staging directories")
}

func TestKeyDependsOnHashOnly(t *testing.T) {
	assert.Equal(t, Key("h1"), Key("h1"))
	assert.NotEqual(t, Key("h1"), Key("h2"))
}

func writeHostile(t *testing.T, path string, headers []tar.Header) {
	file, err := os.Create(path)
	require.NoError(t, err)
	encoder, err := zstd.NewWriter(file)
	require.NoError(t, err)
	archive := tar.NewWriter(encoder)
	for _, header := range headers {
		require.NoError(t, archive.WriteHeader(&header))
	}
	require.NoError(t, archive.Close())
	require.NoError(t, encoder.Close())
	require.NoError(t, file.Close())
}

// rehash makes a tampered archive pass the integrity check, so extraction's
// own path checks are what is tested.
func rehash(t *testing.T, cache *Cache, key string) {
	meta := Meta{}
	require.NoError(t, lock.ReadJSON(cache.metaPath(key), &meta))
	digest, err := hashing.File(cache.archive(key))
	require.NoError(t, err)
	meta.ArchiveXXH3 = digest.String()
	require.NoError(t, lock.WriteJSON(cache.metaPath(key), meta))
}

func TestPruneEvictsLeastRecentlyUsed(t *testing.T) {
	cache := &Cache{Dir: t.TempDir()}
	source := builtPackage(t)
	for _, key := range []string{"old", "mid", "new"} {
		storeBuilt(t, cache, source, key)
	}
	setLastUse(t, cache, "old", 1)
	setLastUse(t, cache, "mid", 2)
	setLastUse(t, cache, "new", 3)
	one := cache.Usage().Bytes / 3

	deleted, err := cache.Prune(2 * one)
	require.NoError(t, err)
	assert.Equal(t, 1, deleted)
	assert.False(t, cache.Has("old"))
	assert.True(t, cache.Has("mid"))
	assert.True(t, cache.Has("new"))

	cleared, err := cache.Clear()
	require.NoError(t, err)
	assert.Equal(t, 2, cleared)
	assert.Zero(t, cache.Usage().Entries)
}

func setLastUse(t *testing.T, cache *Cache, key string, seconds int64) {
	stamp := time.Unix(seconds, 0)
	require.NoError(t, os.Chtimes(cache.metaPath(key), stamp, stamp))
}

func TestAnEntryEvictedDuringRestoreIsAMiss(t *testing.T) {
	cache := &Cache{Dir: t.TempDir()}
	pkg := builtPackage(t)
	storeBuilt(t, cache, pkg, "k")
	require.True(t, cache.Has("k"))
	_, err := cache.Clear() // another checkout's rav cache clear, between Has and Restore
	require.NoError(t, err)

	_, _, err = cache.Restore("k", pkg, t.TempDir(), []string{"dist/**"})
	assert.ErrorIs(t, err, ErrEvicted, "the caller runs the task instead of failing")
}

// A stale file where the entry has a directory, or a symlink in the path,
// is replaced, never failed on or written through.
func TestARestoreReplacesWhateverIsInTheWay(t *testing.T) {
	cache := &Cache{Dir: t.TempDir()}
	source := t.TempDir()
	fixture.File(t, source, "dist/foo/index.js", "built")
	files, err := MatchOutputs(source, []string{"dist/**"})
	require.NoError(t, err)
	require.NoError(t, cache.Store("k", Meta{Task: "t"}, source, files, nil))

	target := t.TempDir()
	fixture.File(t, target, "dist/foo", "a stale file")
	_, _, err = cache.Restore("k", target, t.TempDir(), []string{"dist/**"})
	require.NoError(t, err)
	restored, err := os.ReadFile(filepath.Join(target, "dist/foo/index.js"))
	require.NoError(t, err)
	assert.Equal(t, "built", string(restored))

	outside := t.TempDir()
	linked := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(linked, "dist"), 0o755))
	require.NoError(t, os.Symlink(outside, filepath.Join(linked, "dist", "foo")))
	_, _, err = cache.Restore("k", linked, t.TempDir(), []string{"dist/**"})
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(outside, "index.js"))
	assert.True(t, os.IsNotExist(err), "nothing is written through the link")
}
