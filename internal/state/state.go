// Package state is ravel's per-checkout, per-environment state under
// .ravel/<os>-<arch>/: stamps, output owners, why records, logs, memos and
// the marker clock. The macOS host and a Linux container can share one
// checkout through a bind mount, and flock does not cross that boundary, so
// each environment keeps its own state.
package state

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/social-square/ravel/internal/lock"
)

// DirName is the state directory at the checkout root.
const DirName = ".ravel"

// Store is the state directory of one checkout in one environment.
type Store struct {
	Root string // checkout root
	Dir  string // <root>/.ravel/<os>-<arch>
}

// Environment names this OS and CPU, e.g. "linux-arm64".
func Environment() string { return runtime.GOOS + "-" + runtime.GOARCH }

// Open returns the store for a checkout root.
func Open(root string) *Store {
	return &Store{Root: root, Dir: filepath.Join(root, DirName, Environment())}
}

func (store *Store) path(parts ...string) string {
	return filepath.Join(append([]string{store.Dir}, parts...)...)
}

// StampPath, OwnerPath and the rest name the files in the state layout.
func (store *Store) StampPath(task string) string {
	return store.path("stamps", lock.SafeName(task)+".json")
}
func (store *Store) WhyPath(task string) string {
	return store.path("why", lock.SafeName(task)+".json")
}
func (store *Store) LogPath(task string) string {
	return store.path("logs", lock.SafeName(task)+".log")
}
func (store *Store) MemoPath(pkg string) string { return store.path("memo", lock.SafeName(pkg)+".bin") }
func (store *Store) OwnerPath(pkg, root string) string {
	return store.path("owners", lock.SafeName(pkg), lock.SafeName(root)+".json")
}
func (store *Store) OutputLockPath(pkg, root string) string {
	return store.path("locks", lock.SafeName(pkg), lock.SafeName(root))
}
func (store *Store) WatchLockPath() string { return store.path("watch.lock") }
func (store *Store) GroupsDir() string     { return store.path("groups") }
func (store *Store) TempDir() string       { return store.path("tmp") }
func (store *Store) markerPath() string    { return store.path("marker") }

// Now returns the file system's clock: it rewrites the marker file and
// reads back its mtime. Host edits through a bind mount and the container's
// own clock can disagree (Docker Desktop's VM clock drifts after the Mac
// sleeps), so every time ravel compares with an mtime comes from here.
func (store *Store) Now() (int64, error) {
	// A file of its own per call: two concurrent calls on one marker could
	// each read the other's later write.
	dir := filepath.Dir(store.markerPath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	file, err := os.CreateTemp(dir, "marker-")
	if err != nil {
		return 0, err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.WriteString(strconv.FormatInt(time.Now().UnixNano(), 10)); err != nil {
		return 0, err
	}
	info, err := file.Stat()
	if err != nil {
		return 0, err
	}
	return info.ModTime().UnixNano(), nil
}

// Stamp records the last successful run (or restore) of a task.
type Stamp struct {
	Schema      string            `json:"schema"`
	Hash        string            `json:"hash"`
	DepHashes   map[string]string `json:"depHashes"`
	StartedAtNs int64             `json:"startedAtNs"`
	PathsDigest string            `json:"pathsDigest"` // the sorted input paths; an added or removed input changes it
	Result      string            `json:"result"`      // "ran" or "restored"
	// Context digests the non-file parts of the task hash by name, so the
	// stat path can tell an env, script or lockfile change from none.
	Context map[string]string `json:"context"`
}

// ReadStamp returns the task's stamp, or ok=false when there is none.
func (store *Store) ReadStamp(task string) (Stamp, bool) {
	stamp := Stamp{}
	if err := lock.ReadJSON(store.StampPath(task), &stamp); err != nil {
		return Stamp{}, false
	}
	return stamp, stamp.Hash != ""
}

// WriteStamp writes the task's stamp atomically.
func (store *Store) WriteStamp(task string, stamp Stamp) error {
	stamp.Schema = "ravel/stamp@1"
	return lock.WriteJSON(store.StampPath(task), stamp)
}

// DeleteStamp removes the task's stamp; a missing stamp is fine.
func (store *Store) DeleteStamp(task string) error {
	return removeIfExists(store.StampPath(task))
}

// Owner names the task and hash that last wrote an output root.
type Owner struct {
	Schema string `json:"schema"`
	Task   string `json:"task"`
	Hash   string `json:"hash"`
}

// ReadOwner returns the owner of a package's output root.
func (store *Store) ReadOwner(pkg, root string) (Owner, bool) {
	owner := Owner{}
	if err := lock.ReadJSON(store.OwnerPath(pkg, root), &owner); err != nil {
		return Owner{}, false
	}
	return owner, owner.Task != ""
}

// WriteOwner records the owner of a package's output root.
func (store *Store) WriteOwner(pkg, root string, owner Owner) error {
	owner.Schema = "ravel/owner@1"
	return lock.WriteJSON(store.OwnerPath(pkg, root), owner)
}

// Why records the last decision about a task, for rav why.
type Why struct {
	Schema       string `json:"schema"`
	Task         string `json:"task"`
	Decision     string `json:"decision"` // stat-skip, hash-skip, restored, ran, failed
	Cause        string `json:"cause"`
	RestoredFrom string `json:"restoredFrom,omitempty"`
	Hash         string `json:"hash,omitempty"`
	AtNs         int64  `json:"atNs"`
}

// WriteWhy records the decision about a task.
func (store *Store) WriteWhy(why Why) error {
	why.Schema = "ravel/why@1"
	return lock.WriteJSON(store.WhyPath(why.Task), why)
}

// ReadWhy returns the last decision about a task.
func (store *Store) ReadWhy(task string) (Why, bool) {
	why := Why{}
	if err := lock.ReadJSON(store.WhyPath(task), &why); err != nil {
		return Why{}, false
	}
	return why, true
}

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// RemoveStaleMarkers deletes marker files a killed ravel left between
// creating and removing them. An hour is far longer than any call holds one.
func (store *Store) RemoveStaleMarkers() {
	dir := filepath.Dir(store.markerPath())
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "marker-") {
			continue
		}
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > time.Hour {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}
