// Package lock holds ravel's file locks and atomic file writes. Locks are
// flock(2) locks: advisory, and released by the kernel when the holder dies,
// so a lock can never be left stale by a crash.
package lock

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/google/renameio/v2"
)

// Mode is shared (many readers) or exclusive (one writer).
type Mode int

const (
	Shared Mode = iota
	Exclusive
)

// Request asks for one lock file.
type Request struct {
	Path string
	Mode Mode
}

// retryDelay is how often a blocked lock is retried.
const retryDelay = 25 * time.Millisecond

// AcquireAll takes every requested lock and returns a function that releases
// them. Paths are taken in sorted order, so two callers that need the same
// locks can never deadlock; a path requested twice is taken once, in its
// strongest mode.
func AcquireAll(ctx context.Context, requests []Request) (func(), error) {
	strongest := map[string]Mode{}
	for _, request := range requests {
		strongest[request.Path] = max(strongest[request.Path], request.Mode)
	}
	paths := make([]string, 0, len(strongest))
	for path := range strongest {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	held := []*flock.Flock{}
	release := func() {
		for _, lock := range slices.Backward(held) {
			_ = lock.Unlock()
		}
	}
	for _, path := range paths {
		lock, err := acquire(ctx, path, strongest[path])
		if err != nil {
			release()
			return nil, err
		}
		held = append(held, lock)
	}
	return release, nil
}

func acquire(ctx context.Context, path string, mode Mode) (*flock.Flock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	lock := flock.New(path)
	try := lock.TryLockContext
	if mode == Shared {
		try = lock.TryRLockContext
	}
	locked, err := try(ctx, retryDelay)
	if err != nil {
		return nil, err
	}
	if !locked {
		return nil, ctx.Err()
	}
	return lock, nil
}

// TryExclusive takes an exclusive lock without waiting. It returns ok=false
// when another process holds it.
func TryExclusive(path string) (release func(), ok bool, err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, false, err
	}
	lock := flock.New(path)
	locked, err := lock.TryLock()
	if err != nil || !locked {
		return nil, false, err
	}
	return func() { _ = lock.Unlock() }, true, nil
}

// IsHeld reports whether another process holds an exclusive lock on path.
func IsHeld(path string) bool {
	release, ok, err := TryExclusive(path)
	if err != nil {
		return false
	}
	if ok {
		release()
	}
	return !ok
}

// WriteFile writes data atomically: readers see the old file or the new
// one, never a partial write.
func WriteFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return renameio.WriteFile(path, data, 0o644)
}

// WriteJSON writes a value as indented JSON, atomically.
func WriteJSON(path string, value any) error {
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return WriteFile(path, append(encoded, '\n'))
}

// ReadJSON reads a JSON file; a missing file returns os.ErrNotExist.
func ReadJSON(path string, into any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, into)
}

// SafeName turns a package or task name into a single path component.
func SafeName(name string) string {
	return strings.NewReplacer("/", "__", "#", "--", ":", "_").Replace(name)
}
