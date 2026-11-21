// Package cache is the shared output cache: one directory for the main
// checkout and every worktree, keyed by task hash, OS and CPU.
package cache

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/zeebo/xxh3"

	"github.com/social-square/ravel/internal/hashing"
	"github.com/social-square/ravel/internal/lock"
)

// ErrCorrupt means an entry failed its integrity check and was deleted.
var ErrCorrupt = errors.New("cache entry is corrupt")

// ErrEvicted means the entry disappeared while it was being restored (a
// rav cache prune or clear in another checkout); the caller runs the task.
var ErrEvicted = errors.New("cache entry was evicted")

// Cache is a cache directory.
type Cache struct {
	Dir string
}

// Meta describes one entry.
type Meta struct {
	Schema       string `json:"schema"`
	Key          string `json:"key"`
	Task         string `json:"task"`
	Size         int64  `json:"size"`
	ArchiveXXH3  string `json:"archiveXXH3"`
	CreatedAtNs  int64  `json:"createdAtNs"`
	BuiltIn      string `json:"builtIn"`
	RavelVersion int    `json:"ravelVersion"`
}

// Key derives a cache key from a task hash. The OS and CPU are part of it:
// the macOS host and a Linux container share the cache directory through a
// bind mount, and their outputs differ.
func Key(taskHash string) string {
	return hashing.String(fmt.Sprintf("v%d|%s|%s|%s", hashing.FormatVersion, taskHash, runtime.GOOS, runtime.GOARCH)).String()
}

func (cache *Cache) entryDir(key string) string { return filepath.Join(cache.Dir, "entries", key) }
func (cache *Cache) metaPath(key string) string {
	return filepath.Join(cache.entryDir(key), "meta.json")
}
func (cache *Cache) archive(key string) string {
	return filepath.Join(cache.entryDir(key), "outputs.tar.zst")
}
func (cache *Cache) logPath(key string) string { return filepath.Join(cache.entryDir(key), "log.txt") }
func (cache *Cache) tempRoot() string          { return filepath.Join(cache.Dir, "tmp") }
func (cache *Cache) trashRoot() string         { return filepath.Join(cache.Dir, "trash") }
func (cache *Cache) pruneLockPath() string     { return filepath.Join(cache.Dir, "prune.lock") }

// Has reports whether an entry exists for key.
func (cache *Cache) Has(key string) bool {
	_, err := os.Stat(cache.metaPath(key))
	return err == nil
}

// Store saves a task's outputs and log under key. It builds the entry in a
// temp directory and renames it into place, so a reader sees a whole entry
// or none. If another writer stored the same key first, its entry is kept:
// both hold the same content.
func (cache *Cache) Store(key string, meta Meta, packageDir string, files []string, log []byte) error {
	if err := os.MkdirAll(cache.tempRoot(), 0o755); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(cache.tempRoot(), key+"-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)

	archive, err := os.Create(filepath.Join(staging, "outputs.tar.zst"))
	if err != nil {
		return err
	}
	hasher := xxh3.New128()
	size, writeErr := writeArchive(io.MultiWriter(archive, hasher), packageDir, files)
	closeErr := archive.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(staging, "log.txt"), log, 0o644); err != nil {
		return err
	}
	meta.Schema = "ravel/cache-entry@1"
	meta.Key = key
	meta.Size = size
	meta.ArchiveXXH3 = hashing.Digest(hasher.Sum128().Bytes()).String()
	meta.CreatedAtNs = time.Now().UnixNano()
	meta.RavelVersion = hashing.FormatVersion
	if err := lock.WriteJSON(filepath.Join(staging, "meta.json"), meta); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cache.entryDir(key)), 0o755); err != nil {
		return err
	}
	if err := os.Rename(staging, cache.entryDir(key)); err != nil {
		if cache.Has(key) {
			return nil // another writer won the race with identical content
		}
		return err
	}
	return nil
}

// Restore unpacks the entry for key into packageDir, replacing the files the
// output globs match. It returns the entry's log for replay. A corrupt entry
// is deleted and ErrCorrupt returned, so the caller runs the task instead.
func (cache *Cache) Restore(key, packageDir, scratchDir string, globs []string) ([]byte, Meta, error) {
	meta := Meta{}
	if err := lock.ReadJSON(cache.metaPath(key), &meta); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, Meta{}, ErrEvicted
		}
		return nil, Meta{}, err
	}
	actual, err := hashing.File(cache.archive(key))
	if err != nil || actual.String() != meta.ArchiveXXH3 {
		cache.discard(key)
		return nil, Meta{}, ErrCorrupt
	}
	log, err := os.ReadFile(cache.logPath(key))
	if err != nil {
		cache.discard(key)
		return nil, Meta{}, ErrCorrupt
	}
	if err := os.MkdirAll(scratchDir, 0o755); err != nil {
		return nil, Meta{}, err
	}
	staging, err := os.MkdirTemp(scratchDir, "restore-")
	if err != nil {
		return nil, Meta{}, err
	}
	defer os.RemoveAll(staging)

	restored, err := extractArchive(cache.archive(key), staging)
	if errors.Is(err, errUnsafePath) {
		cache.discard(key)
		return nil, Meta{}, ErrCorrupt
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, Meta{}, ErrEvicted // nothing was swapped in yet
	}
	if err != nil {
		return nil, Meta{}, err
	}
	if err := swapIn(staging, packageDir, restored, globs); err != nil {
		return nil, Meta{}, err
	}
	now := time.Now()
	_ = os.Chtimes(cache.metaPath(key), now, now) // last use, for eviction
	return log, meta, nil
}

// discard removes an entry by renaming it into the trash first, so a reader
// that already opened one of its files keeps a valid file.
func (cache *Cache) discard(key string) {
	if err := os.MkdirAll(cache.trashRoot(), 0o755); err != nil {
		return
	}
	trash, err := os.MkdirTemp(cache.trashRoot(), key+"-")
	if err != nil {
		return
	}
	_ = os.Remove(trash)
	if os.Rename(cache.entryDir(key), trash) == nil {
		_ = os.RemoveAll(trash)
	}
}
