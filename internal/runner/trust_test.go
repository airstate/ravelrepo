package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/config"
	"github.com/social-square/ravel/internal/filter"
	"github.com/social-square/ravel/internal/fixture"
	"github.com/social-square/ravel/internal/graph"
	"github.com/social-square/ravel/internal/hashing"
	"github.com/social-square/ravel/internal/inputs"
	"github.com/social-square/ravel/internal/state"
	"github.com/social-square/ravel/internal/workspace"
)

// runWith is box.run with the engine fields a watch cycle sets.
func (box sandbox) runWith(t *testing.T, configure func(*Engine)) map[string]Result {
	t.Helper()
	ws, err := workspace.Load(box.root)
	require.NoError(t, err)
	cfg, err := config.Load(filepath.Join(box.root, "ravel.json"))
	require.NoError(t, err)
	names, err := filter.Select(ws, []string{"@x/lib"})
	require.NoError(t, err)
	built, err := graph.Build(ws, cfg, []string{"build"}, names, false)
	require.NoError(t, err)
	engine := &Engine{Root: box.root, WS: ws, Config: cfg, Graph: built, Store: state.Open(box.root), Reporter: &recorder{}, Environ: os.Environ()}
	configure(engine)
	results, err := engine.Run(context.Background())
	require.NoError(t, err)
	byTask := map[string]Result{}
	for _, result := range results {
		byTask[result.Task] = result
	}
	return byTask
}

// staleMemo edits lib's input, then rewrites its memo entry to the new
// facts with the OLD digest: what the memo would hold if the file's new
// attributes became visible before its new content was hashed.
func staleMemo(t *testing.T, box sandbox) {
	t.Helper()
	path := filepath.Join(box.root, "packages/lib/src/a.txt")
	memoPath := state.Open(box.root).MemoPath("@x/lib")
	memo := hashing.LoadMemo(memoPath)
	old := memo.Entries["src/a.txt"]
	require.NotEmpty(t, old.Digest)
	fixture.File(t, box.root, "packages/lib/src/a.txt", "lib-a changed\n")
	stat, err := inputs.StatPath(path, false)
	require.NoError(t, err)
	memo.Remember("src/a.txt", stat, old.Digest)
	require.NoError(t, memo.Save(memoPath, stat.ChangedNs()+1)) // not racy: the entry looks settled
}

func TestAPathAWatchEventNamedIsReadFresh(t *testing.T) {
	box := newDefaultSandbox(t, "")
	box.run(t, []string{"build"}, []string{"@x/lib"}, Options{})
	staleMemo(t, box)

	dirty := map[string]bool{"@x/lib#build": true}
	trusting := box.runWith(t, func(engine *Engine) { engine.WatchDirty = dirty })
	assert.Equal(t, OutcomeHashSkip, trusting["@x/lib#build"].Outcome, "the hazard: a stale memo entry hides the edit")

	staleMemo(t, box)
	fresh := box.runWith(t, func(engine *Engine) {
		engine.WatchDirty = dirty
		engine.WatchChanged = map[string]map[string]bool{"packages/lib": {"src/a.txt": true}}
	})
	assert.Equal(t, OutcomeRan, fresh["@x/lib#build"].Outcome, "the path the event named was read, not looked up")
}

func TestContentOnlyModeNeverTrustsFileTimes(t *testing.T) {
	box := newDefaultSandbox(t, "")
	box.run(t, []string{"build"}, []string{"@x/lib"}, Options{}) // fills the memo
	config := filepath.Join(box.root, "ravel.json")
	content, err := os.ReadFile(config)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(config, append([]byte(`{"trustModificationTimes": false, `), content[1:]...), 0o644))

	second, _ := box.run(t, []string{"build"}, []string{"@x/lib"}, Options{})
	assert.Equal(t, OutcomeHashSkip, second["@x/lib#build"].Outcome, "no stat path: unchanged content is a hash-skip")

	staleMemo(t, box)
	third, _ := box.run(t, []string{"build"}, []string{"@x/lib"}, Options{})
	assert.Equal(t, OutcomeRan, third["@x/lib#build"].Outcome, "the memo is never consulted")
}
