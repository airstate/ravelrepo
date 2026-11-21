package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStoreLivesUnderTheEnvironmentDirectory(t *testing.T) {
	root := t.TempDir()
	store := Open(root)

	assert.Equal(t, filepath.Join(root, ".ravel", Environment()), store.Dir)
	assert.Equal(t, filepath.Join(store.Dir, "stamps", "@x__core--build.json"), store.StampPath("@x/core#build"))
}

func TestNowFollowsTheFileSystemClock(t *testing.T) {
	store := Open(t.TempDir())
	first, err := store.Now()
	require.NoError(t, err)
	time.Sleep(10 * time.Millisecond)
	second, err := store.Now()
	require.NoError(t, err)
	assert.Greater(t, second, first)

	probe := filepath.Join(t.TempDir(), "probe")
	require.NoError(t, os.WriteFile(probe, nil, 0o644))
	info, err := os.Stat(probe)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, info.ModTime().UnixNano(), second, "a file written later is not older than the marker")
}

func TestStampLifecycle(t *testing.T) {
	store := Open(t.TempDir())
	_, ok := store.ReadStamp("@x/core#build")
	assert.False(t, ok)

	require.NoError(t, store.WriteStamp("@x/core#build", Stamp{Hash: "h1", DepHashes: map[string]string{"@x/p#build": "d"}, StartedAtNs: 5, Result: "ran"}))
	stamp, ok := store.ReadStamp("@x/core#build")
	require.True(t, ok)
	assert.Equal(t, "h1", stamp.Hash)
	assert.Equal(t, "ravel/stamp@1", stamp.Schema)

	require.NoError(t, store.DeleteStamp("@x/core#build"))
	require.NoError(t, store.DeleteStamp("@x/core#build"), "deleting twice is fine")
	_, ok = store.ReadStamp("@x/core#build")
	assert.False(t, ok)
}

func TestOwnersAndWhy(t *testing.T) {
	store := Open(t.TempDir())
	require.NoError(t, store.WriteOwner("@x/core", "dist", Owner{Task: "@x/core#build", Hash: "h"}))
	owner, ok := store.ReadOwner("@x/core", "dist")
	require.True(t, ok)
	assert.Equal(t, "@x/core#build", owner.Task)
	_, ok = store.ReadOwner("@x/core", ".next")
	assert.False(t, ok)

	require.NoError(t, store.WriteWhy(Why{Task: "@x/core#build", Decision: "ran", Cause: "input src/a.ts changed"}))
	why, ok := store.ReadWhy("@x/core#build")
	require.True(t, ok)
	assert.Equal(t, "input src/a.ts changed", why.Cause)
}

func TestStaleMarkersAreRemovedAndFreshOnesKept(t *testing.T) {
	store := Open(t.TempDir())
	_, err := store.Now()
	require.NoError(t, err)
	dir := filepath.Dir(store.markerPath())
	old, fresh := filepath.Join(dir, "marker-old"), filepath.Join(dir, "marker-fresh")
	require.NoError(t, os.WriteFile(old, nil, 0o644))
	require.NoError(t, os.WriteFile(fresh, nil, 0o644))
	twoHoursAgo := time.Now().Add(-2 * time.Hour)
	require.NoError(t, os.Chtimes(old, twoHoursAgo, twoHoursAgo))

	store.RemoveStaleMarkers()
	_, err = os.Stat(old)
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(fresh)
	assert.NoError(t, err, "a marker in use is never touched")
}
