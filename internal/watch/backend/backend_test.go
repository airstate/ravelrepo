package backend

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// waitForPath reads events until one names path. Real backends coalesce and
// reorder, so this only asserts "at least one, eventually".
func waitForPath(t *testing.T, backend Backend, path string) {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(filepath.Dir(path))
	require.NoError(t, err)
	want := map[string]bool{path: true, filepath.Join(resolved, filepath.Base(path)): true}
	deadline := time.After(10 * time.Second)
	for {
		select {
		case event := <-backend.Events():
			if want[event.Path] {
				return
			}
		case <-deadline:
			t.Fatalf("no event for %s", path)
		}
	}
}

func TestRealBackendReportsWritesSavesAndDeletes(t *testing.T) {
	root := t.TempDir()
	backend, err := New()
	require.NoError(t, err)
	defer backend.Close()
	require.NoError(t, backend.Add(root))

	file := filepath.Join(root, "a.txt")
	require.NoError(t, os.WriteFile(file, []byte("one"), 0o644))
	waitForPath(t, backend, file)

	temp := filepath.Join(root, ".a.txt.tmp")
	require.NoError(t, os.WriteFile(temp, []byte("two"), 0o644))
	require.NoError(t, os.Rename(temp, file)) // an editor's atomic save
	waitForPath(t, backend, file)

	require.NoError(t, os.Remove(file))
	waitForPath(t, backend, file)
}

func TestRealBackendSeesANewDirectory(t *testing.T) {
	root := t.TempDir()
	backend, err := New()
	require.NoError(t, err)
	defer backend.Close()
	require.NoError(t, backend.Add(root))

	dir := filepath.Join(root, "sub")
	require.NoError(t, os.Mkdir(dir, 0o755))
	waitForPath(t, backend, dir)
}

func TestFakeBackend(t *testing.T) {
	fake := NewFake()
	require.NoError(t, fake.Add("/a"))
	require.True(t, fake.Watching("/a"))
	fake.Emit(Event{Path: "/a/x"})
	require.Equal(t, "/a/x", (<-fake.Events()).Path)
	require.NoError(t, fake.Remove("/a"))
	require.False(t, fake.Watching("/a"))
}
