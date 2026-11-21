package cache

import (
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/social-square/ravel/internal/lock"
)

// Usage is the cache's size and entry count.
type Usage struct {
	Entries int   `json:"entries"`
	Bytes   int64 `json:"bytes"`
}

type entryInfo struct {
	key       string
	size      int64
	lastUseNs int64
}

// entries lists every entry with its size and last use. The sum comes from
// the meta files, not a running index, because a host and a container can
// write the same cache and flock does not coordinate them.
func (cache *Cache) entries() []entryInfo {
	dirs, err := os.ReadDir(filepath.Join(cache.Dir, "entries"))
	if err != nil {
		return nil
	}
	found := []entryInfo{}
	for _, dir := range dirs {
		meta := Meta{}
		if lock.ReadJSON(cache.metaPath(dir.Name()), &meta) != nil {
			continue // a half-written or foreign entry; Prune leaves it alone
		}
		info, err := os.Stat(cache.metaPath(dir.Name()))
		if err != nil {
			continue
		}
		found = append(found, entryInfo{key: dir.Name(), size: meta.Size, lastUseNs: info.ModTime().UnixNano()})
	}
	return found
}

// Usage sums the cache.
func (cache *Cache) Usage() Usage {
	usage := Usage{}
	for _, entry := range cache.entries() {
		usage.Entries++
		usage.Bytes += entry.size
	}
	return usage
}

// Prune deletes the least recently used entries until the cache fits in
// maxBytes. It returns how many it deleted. Only one pruner runs at a time;
// a second one returns at once.
func (cache *Cache) Prune(maxBytes int64) (int, error) {
	if err := os.MkdirAll(cache.Dir, 0o755); err != nil {
		return 0, err
	}
	release, ok, err := lock.TryExclusive(cache.pruneLockPath())
	if err != nil || !ok {
		return 0, err
	}
	defer release()
	entries := cache.entries()
	total := int64(0)
	for _, entry := range entries {
		total += entry.size
	}
	slices.SortFunc(entries, func(a, b entryInfo) int { return int(min(max(a.lastUseNs-b.lastUseNs, -1), 1)) })
	deleted := 0
	for _, entry := range entries {
		if total <= maxBytes {
			break
		}
		cache.discard(entry.key)
		total -= entry.size
		deleted++
	}
	_ = os.RemoveAll(cache.trashRoot())
	cache.removeStaleStaging()
	return deleted, nil
}

// Clear deletes every entry.
func (cache *Cache) Clear() (int, error) {
	return cache.Prune(-1)
}

// staleStagingAge is how old a staging directory must be to belong to a
// store that was killed rather than one still running.
const staleStagingAge = time.Hour

// removeStaleStaging deletes staging directories a killed store left in tmp/.
func (cache *Cache) removeStaleStaging() {
	entries, err := os.ReadDir(cache.tempRoot())
	if err != nil {
		return
	}
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > staleStagingAge {
			_ = os.RemoveAll(filepath.Join(cache.tempRoot(), entry.Name()))
		}
	}
}
