package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/config"
	"github.com/social-square/ravel/internal/fixture"
	"github.com/social-square/ravel/internal/graph"
	"github.com/social-square/ravel/internal/state"
	"github.com/social-square/ravel/internal/supervisor"
	"github.com/social-square/ravel/internal/workspace"
)

func TestASecondCheckoutRestoresFromTheSharedCache(t *testing.T) {
	shared := t.TempDir()
	main := newDefaultSandbox(t, shared)
	main.run(t, []string{"build"}, nil, Options{Label: "main"})

	worktree := newSandbox(t, shared, nil)
	worktree.counters = main.counters // same scripts, so the same hashes
	writeSandbox(t, worktree, defaultScripts(main))
	results, reporter := worktree.run(t, []string{"build"}, nil, Options{Label: ".claude/worktrees/feature"})

	assert.Equal(t, OutcomeRestored, results["@x/lib#build"].Outcome)
	assert.Equal(t, OutcomeRestored, results["@x/app#build"].Outcome)
	assert.Contains(t, results["@x/lib#build"].Cause, "built in main")
	assert.Equal(t, 1, main.runs(t, "lib"), "no build ran in the second checkout")
	assert.Contains(t, reporter.lines, "@x/lib#build: built", "the log is replayed")
	content, err := os.ReadFile(filepath.Join(worktree.root, "packages", "lib", "dist", "out.txt"))
	require.NoError(t, err)
	assert.Equal(t, "lib-a\n", string(content))

	again, _ := worktree.run(t, []string{"build"}, nil, Options{})
	assert.Equal(t, OutcomeStatSkip, again["@x/lib#build"].Outcome, "a restore writes the checkout's own stamp")
}

func TestLocalCacheModeNeverRestores(t *testing.T) {
	shared := t.TempDir()
	main := newDefaultSandbox(t, shared)
	main.run(t, []string{"build"}, nil, Options{})
	worktree := newSandbox(t, shared, nil)
	worktree.counters = main.counters
	writeSandbox(t, worktree, defaultScripts(main))

	results, _ := worktree.run(t, []string{"build"}, nil, Options{NoCache: true})
	assert.Equal(t, OutcomeRan, results["@x/lib#build"].Outcome)
}

func TestOverlappingOutputsNeverSkipOverAnotherTasksFiles(t *testing.T) {
	for _, withCache := range []bool{false, true} {
		name := map[bool]string{false: "through a run", true: "through a restore"}[withCache]
		t.Run(name, func(t *testing.T) {
			cacheDir := ""
			if withCache {
				cacheDir = t.TempDir()
			}
			box := newDefaultSandbox(t, cacheDir)
			box.run(t, []string{"build"}, []string{"@x/lib"}, Options{}) // H1: dist from build
			fixture.File(t, box.root, "packages/lib/src/a.txt", "edited\n")
			box.run(t, []string{"build:no-check"}, []string{"@x/lib"}, Options{}) // overwrites dist
			fixture.File(t, box.root, "packages/lib/src/a.txt", "lib-a\n")        // back to H1's inputs

			results, _ := box.run(t, []string{"build"}, []string{"@x/lib"}, Options{})
			assert.NotEqual(t, OutcomeStatSkip, results["@x/lib#build"].Outcome)
			assert.NotEqual(t, OutcomeHashSkip, results["@x/lib#build"].Outcome)
			content, err := os.ReadFile(filepath.Join(box.root, "packages", "lib", "dist", "out.txt"))
			require.NoError(t, err)
			assert.Equal(t, "lib-a\n", string(content), "dist holds build's output again, not build:no-check's")
		})
	}
}

func TestPersistentTasksInRun(t *testing.T) {
	box := newDefaultSandbox(t, "")
	scripts := defaultScripts(box)
	scripts["app"]["dev"] = "echo serving; exit 0"
	scripts["lib"]["dev"] = "echo crashing; exit 7"
	writeSandbox(t, box, scripts)

	results, _ := box.run(t, []string{"dev"}, []string{"@x/app"}, Options{})
	assert.Equal(t, OutcomeExited, results["@x/app#dev"].Outcome, "a persistent task that exits 0 is fine")

	failed, _ := box.run(t, []string{"dev"}, nil, Options{})
	assert.Equal(t, OutcomeFailed, failed["@x/lib#dev"].Outcome)
}

func TestCancellingStopsPersistentTasks(t *testing.T) {
	box := newDefaultSandbox(t, "")
	scripts := defaultScripts(box)
	scripts["app"]["dev"] = "echo up; sleep 300 & wait"
	writeSandbox(t, box, scripts)
	ws, err := workspace.Load(box.root)
	require.NoError(t, err)
	cfg, err := config.Load(filepath.Join(box.root, "ravel.json"))
	require.NoError(t, err)
	built, err := graph.Build(ws, cfg, []string{"dev"}, []string{"@x/app"}, false)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	// Cancel once the server is up, not after a guessed delay: on a slow
	// machine a timer could fire before the server ever started.
	reporter := &cancelOnLine{recorder: &recorder{}, task: "@x/app#dev", line: "up", cancel: cancel}
	engine := &Engine{Root: box.root, WS: ws, Config: cfg, Graph: built, Store: state.Open(box.root), Reporter: reporter, Environ: os.Environ()}

	results, err := engine.Run(ctx)
	require.NoError(t, err)
	outcomes := map[string]Outcome{}
	for _, result := range results {
		outcomes[result.Task] = result.Outcome
	}
	require.Contains(t, outcomes, "@x/app#dev", "the server started")
	assert.Equal(t, OutcomeCancelled, outcomes["@x/app#dev"])
}

// cancelOnLine cancels a run when a task prints a line.
type cancelOnLine struct {
	*recorder
	task, line string
	cancel     context.CancelFunc
}

func (reporter *cancelOnLine) TaskLine(task string, stream supervisor.Stream, line string) {
	reporter.recorder.TaskLine(task, stream, line)
	if task == reporter.task && line == reporter.line {
		reporter.cancel()
	}
}
