package watch

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/fixture"
	"github.com/social-square/ravel/internal/watch/backend"
	"github.com/social-square/ravel/internal/workspace"
)

// hookBackend runs a hook before each Add, to put a file-system change in
// the window between a walk and its watches.
type hookBackend struct {
	backend.Backend
	hook func(dir string)
}

func (h *hookBackend) Add(dir string) error {
	if h.hook != nil {
		h.hook(dir)
	}
	return h.Backend.Add(dir)
}

type eventRecorder struct {
	mutex sync.Mutex
	paths []string
	rels  []string
}

func (r *eventRecorder) saw(path string) bool {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	for _, p := range r.paths {
		if p == path {
			return true
		}
	}
	return false
}

// drive classifies every event as the engine's loop does (single goroutine).
func drive(t *testing.T, tr *tree, events <-chan backend.Event, rec *eventRecorder, mutex *sync.Mutex) {
	go func() {
		for event := range events {
			mutex.Lock()
			change, ok := tr.classify(event.Path)
			mutex.Unlock()
			rec.mutex.Lock()
			rec.paths = append(rec.paths, event.Path)
			if ok {
				rec.rels = append(rec.rels, change.rels...)
			}
			rec.mutex.Unlock()
		}
	}()
}

func dirFixture(t *testing.T) (string, string) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	fixture.File(t, root, "pkg/d/f.txt", "f\n")
	return root, filepath.Join(root, "pkg")
}

func TestARecreatedDirectoryIsWatchedAgain(t *testing.T) {
	root, pkgDir := dirFixture(t)
	real, err := backend.New()
	require.NoError(t, err)
	defer real.Close()
	tr := newTree(root, real)
	pkg := &workspace.Package{Name: "p", Dir: "pkg"}
	tr.packages = []*workspace.Package{pkg}
	require.NoError(t, real.Add(root))
	_, err = tr.rescan(pkg)
	require.NoError(t, err)
	rec, mutex := &eventRecorder{}, &sync.Mutex{}
	drive(t, tr, real.Events(), rec, mutex)

	d := filepath.Join(pkgDir, "d")
	require.NoError(t, os.WriteFile(filepath.Join(d, "before.txt"), []byte("x"), 0o644))
	require.Eventually(t, func() bool { return rec.saw(filepath.Join(d, "before.txt")) }, 5*time.Second, 10*time.Millisecond, "sanity")

	require.NoError(t, os.RemoveAll(d))
	time.Sleep(300 * time.Millisecond)
	require.NoError(t, os.MkdirAll(d, 0o755))
	require.Eventually(t, func() bool { return rec.saw(d) }, 5*time.Second, 10*time.Millisecond, "the re-create of d is reported")
	time.Sleep(300 * time.Millisecond)
	after := filepath.Join(d, "after.txt")
	require.NoError(t, os.WriteFile(after, []byte("y"), 0o644))
	require.Eventually(t, func() bool { return rec.saw(after) }, 10*time.Second, 10*time.Millisecond, "an edit under the re-created directory arrives")
}

func TestADirectoryMadeDuringTheWalkIsWatched(t *testing.T) {
	root, pkgDir := dirFixture(t)
	real, err := backend.New()
	require.NoError(t, err)
	defer real.Close()
	a := filepath.Join(pkgDir, "a")
	hooked := &hookBackend{Backend: real}
	tr := newTree(root, hooked)
	pkg := &workspace.Package{Name: "p", Dir: "pkg"}
	tr.packages = []*workspace.Package{pkg}
	require.NoError(t, hooked.Add(root))
	_, err = tr.rescan(pkg)
	require.NoError(t, err)
	// Between Walk listing a/ and Add(a): a subdirectory and a file appear.
	hooked.hook = func(dir string) {
		if dir == a {
			require.NoError(t, os.MkdirAll(filepath.Join(a, "b"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(a, "b", "made.txt"), []byte("m"), 0o644))
		}
	}
	rec, mutex := &eventRecorder{}, &sync.Mutex{}
	drive(t, tr, real.Events(), rec, mutex)

	require.NoError(t, os.Mkdir(a, 0o755))
	require.Eventually(t, func() bool { return rec.saw(a) }, 5*time.Second, 10*time.Millisecond)
	time.Sleep(500 * time.Millisecond)
	later := filepath.Join(a, "b", "later.txt")
	require.NoError(t, os.WriteFile(later, []byte("l"), 0o644))
	require.Eventually(t, func() bool { return rec.saw(later) }, 10*time.Second, 10*time.Millisecond, "a/b, made between the walk and the watches, is watched")
}

func TestAnOverflowRescans(t *testing.T) {
	box := newSandbox(t, swap, nil)
	eventually(t, func() bool { return box.count("app") == 1 }, "app starts")
	fixture.File(t, box.root, "packages/lib/src/burst/new.txt", "n\n")
	box.fake.Emit(backend.Event{Overflow: true})
	eventually(t, func() bool { return box.fake.Watching(filepath.Join(box.root, "packages/lib/src/burst")) }, "an overflow rescans, so a directory made during it is watched")
}

// Deleted and created again before the watch handles either event, a
// directory often gets the freed inode number back (ext4, overlayfs) while
// its kernel watch died: an equal inode must not pass for the same watch.
func TestADirectoryRecreatedBeforeItsEventsAreHandledIsWatched(t *testing.T) {
	root, pkgDir := dirFixture(t)
	real, err := backend.New()
	require.NoError(t, err)
	defer real.Close()
	tr := newTree(root, real)
	pkg := &workspace.Package{Name: "p", Dir: "pkg"}
	tr.packages = []*workspace.Package{pkg}
	require.NoError(t, real.Add(root))
	_, err = tr.rescan(pkg)
	require.NoError(t, err)
	d := filepath.Join(pkgDir, "d")
	require.NoError(t, os.RemoveAll(d))
	require.NoError(t, os.MkdirAll(d, 0o755))

	rec, mutex := &eventRecorder{}, &sync.Mutex{}
	drive(t, tr, real.Events(), rec, mutex)
	require.Eventually(t, func() bool { return rec.saw(d) }, 10*time.Second, 10*time.Millisecond, "the re-create of d is reported")
	after := filepath.Join(d, "after.txt")
	require.Eventually(t, func() bool {
		_ = os.WriteFile(after, []byte("y"), 0o644) // rewritten until seen: the re-watch races this write
		return rec.saw(after)
	}, 10*time.Second, 50*time.Millisecond, "an edit under the re-created directory arrives")
}

// An overflow rescans even when the config cannot be read at that moment.
func TestAnOverflowRescansWhileTheConfigIsInvalid(t *testing.T) {
	box := newSandbox(t, swap, nil)
	eventually(t, func() bool { return box.count("app") == 1 }, "app starts")
	fixture.File(t, box.root, "ravel.json", `{"tasks": {`) // half written
	fixture.File(t, box.root, "packages/lib/src/burst/new.txt", "n\n")
	box.fake.Emit(backend.Event{Overflow: true})
	eventually(t, func() bool { return box.fake.Watching(filepath.Join(box.root, "packages/lib/src/burst")) }, "the overflow rescanned")
}
