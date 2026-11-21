package lock

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExclusiveExcludesAndSharedShares(t *testing.T) {
	path := filepath.Join(t.TempDir(), "locks", "dist")
	ctx := context.Background()

	readerOne, err := AcquireAll(ctx, []Request{{path, Shared}})
	require.NoError(t, err)
	readerTwo, err := AcquireAll(ctx, []Request{{path, Shared}})
	require.NoError(t, err, "two readers share the lock")

	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	_, err = AcquireAll(short, []Request{{path, Exclusive}})
	assert.Error(t, err, "a writer waits while readers hold the lock")

	readerOne()
	readerTwo()
	writer, err := AcquireAll(ctx, []Request{{path, Exclusive}})
	require.NoError(t, err)
	assert.True(t, IsHeld(path))
	writer()
	assert.False(t, IsHeld(path))
}

func TestWritersAreMutuallyExclusive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	var inside, overlaps atomic.Int32
	done := make(chan struct{})
	for range 8 {
		go func() {
			defer func() { done <- struct{}{} }()
			release, err := AcquireAll(context.Background(), []Request{{path, Exclusive}})
			if err != nil {
				return
			}
			if inside.Add(1) > 1 {
				overlaps.Add(1)
			}
			time.Sleep(5 * time.Millisecond)
			inside.Add(-1)
			release()
		}()
	}
	for range 8 {
		<-done
	}
	assert.Zero(t, overlaps.Load())
}

func TestDuplicatePathsTakeTheStrongestModeOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	release, err := AcquireAll(context.Background(), []Request{{path, Shared}, {path, Exclusive}})
	require.NoError(t, err)
	assert.True(t, IsHeld(path))
	release()
}

func TestAtomicJSONRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "deep", "stamp.json")
	require.NoError(t, WriteJSON(path, map[string]int{"a": 1}))
	read := map[string]int{}
	require.NoError(t, ReadJSON(path, &read))
	assert.Equal(t, map[string]int{"a": 1}, read)

	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temp file is left behind")
}

func TestSafeName(t *testing.T) {
	assert.Equal(t, "@social-square__core--build_no-check", SafeName("@social-square/core#build:no-check"))
}
