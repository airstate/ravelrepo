package watch

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jonboulle/clockwork"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/fixture"
	"github.com/social-square/ravel/internal/output"
	"github.com/social-square/ravel/internal/state"
	"github.com/social-square/ravel/internal/watch/backend"
)

// The sandbox: lib <- app, and other (which also depends on lib) is never
// selected. Servers append a line to starts/<name> when they start.
type sandbox struct {
	root, marks string
	fake        *backend.Fake
	cancel      context.CancelFunc
	done        chan error
}

func serverScript(marks, name string) string {
	return "echo up >> " + filepath.Join(marks, name) + "; trap 'exit 0' INT TERM; while true; do sleep 0.02; done"
}

func newSandbox(t *testing.T, devConfig string, clock clockwork.Clock) *sandbox {
	t.Helper()
	marks := t.TempDir()
	box := &sandbox{root: t.TempDir(), marks: marks, fake: backend.NewFake()}
	config := `{"tasks": {
		"build:no-check": {"dependsOn": ["^build:no-check"], "outputs": ["dist/**"]},
		"dev": ` + devConfig + `
	}}`
	build := "mkdir -p dist && cat src/* > dist/out && echo x >> " + filepath.Join(marks, "builds-")
	fixture.WriteAt(t, box.root, fixture.Workspace{Config: config, Files: map[string]string{".gitignore": "dist/\n.ravel/\n"}, Packages: []fixture.Package{
		{Name: "@x/lib", Dir: "packages/lib", Scripts: map[string]string{"build:no-check": build + "lib"}, Files: map[string]string{"src/a.txt": "a\n", "src/a_test.txt": "t\n"}},
		{Name: "@x/app", Dir: "apps/app", Deps: []string{"@x/lib"}, Scripts: map[string]string{"build:no-check": build + "app", "dev": serverScript(marks, "app")}, Files: map[string]string{"src/b.txt": "b\n"}},
		{Name: "@x/other", Dir: "apps/other", Deps: []string{"@x/lib"}, Scripts: map[string]string{"build:no-check": build + "other", "dev": serverScript(marks, "other")}, Files: map[string]string{"src/c.txt": "c\n"}},
	}})
	if clock == nil {
		clock = clockwork.NewRealClock()
	}
	engine := &Engine{
		Root: box.root, Tasks: []string{"dev"}, Filters: []string{"@x/app..."},
		Store: state.Open(box.root), Printer: &output.Printer{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}, Mode: output.ModeHuman, Now: time.Now},
		Environ: os.Environ(), Backend: box.fake, Clock: clock, Debounce: 20 * time.Millisecond,
	}
	ctx, cancel := context.WithCancel(context.Background())
	box.cancel, box.done = cancel, make(chan error, 1)
	go func() { box.done <- engine.Run(ctx) }()
	t.Cleanup(box.stop)
	return box
}

func (box *sandbox) stop() {
	box.cancel()
	select {
	case <-box.done:
	case <-time.After(20 * time.Second):
	}
}

func (box *sandbox) count(name string) int {
	content, _ := os.ReadFile(filepath.Join(box.marks, name))
	return strings.Count(string(content), "\n")
}

func (box *sandbox) edit(t *testing.T, rel, content string) {
	fixture.File(t, box.root, rel, content)
	box.fake.Emit(backend.Event{Path: filepath.Join(box.root, rel)})
}

func (box *sandbox) status(t *testing.T) Status {
	status, _ := ReadStatus(box.root)
	return status
}

func eventually(t *testing.T, condition func() bool, message string) {
	t.Helper()
	require.Eventually(t, condition, 15*time.Second, 10*time.Millisecond, message)
}

const swap = `{"persistent": true, "dependsOn": ["build:no-check"], "restart": "swap", "stopGraceMs": 500}`

func TestStartsOnlyTheSelectedGraph(t *testing.T) {
	box := newSandbox(t, swap, nil)
	eventually(t, func() bool { return box.count("app") == 1 }, "app starts")
	eventually(t, func() bool { return len(box.status(t).Tasks) > 0 }, "status written")
	assert.Len(t, box.status(t).Tasks, 1, "lib has no dev script: its no-op dev node starts no process")

	box.edit(t, "packages/lib/src/a.txt", "a changed\n")
	eventually(t, func() bool { return box.count("app") == 2 }, "a dependency change restarts app")
	eventually(t, func() bool { return box.status(t).CyclesDone >= 1 }, "the cycle finished")
	assert.Zero(t, box.count("other"), "other depends on lib but is not in the graph, so it never starts")
	assert.Zero(t, box.count("builds-other"))
	assert.True(t, box.fake.Watching(filepath.Join(box.root, "packages", "lib", "src")))
	assert.False(t, box.fake.Watching(filepath.Join(box.root, "apps", "other", "src")), "a package outside the graph is not watched")
}

func TestAnInputOutsideTheBuildRestartsNothing(t *testing.T) {
	box := newSandbox(t, swap, nil)
	eventually(t, func() bool { return box.count("app") == 1 }, "app starts")
	builds := box.count("builds-lib")

	box.edit(t, "packages/lib/dist/out", "an output, not an input\n")
	box.edit(t, "packages/lib/src/a.txt", "a\n") // touched, same content
	eventually(t, func() bool { return box.status(t).CyclesDone >= 1 }, "the cycle finished")
	assert.Equal(t, 1, box.count("app"), "an unchanged hash restarts nothing")
	assert.Equal(t, builds, box.count("builds-lib"))
}

func TestRestartFalseKeepsTheServerButStillRebuilds(t *testing.T) {
	box := newSandbox(t, `{"persistent": true, "dependsOn": ["build:no-check"], "stopGraceMs": 500}`, nil)
	eventually(t, func() bool { return box.count("app") == 1 }, "app starts")

	box.edit(t, "packages/lib/src/a.txt", "a changed\n")
	eventually(t, func() bool { return box.count("builds-lib") == 2 }, "rerunDependencies rebuilds lib")
	eventually(t, func() bool { return box.status(t).CyclesDone >= 1 }, "the cycle finished")
	assert.Equal(t, 1, box.count("app"), "restart: false never restarts")
}

func TestNoRerunDependenciesLeavesDependenciesAlone(t *testing.T) {
	box := newSandbox(t, `{"persistent": true, "dependsOn": ["build:no-check"], "rerunDependencies": false, "stopGraceMs": 500}`, nil)
	eventually(t, func() bool { return box.count("app") == 1 }, "app starts")

	box.edit(t, "packages/lib/src/a.txt", "a changed\n")
	eventually(t, func() bool { return box.status(t).Dropped >= 1 }, "the watch judged the edit")
	assert.Zero(t, box.status(t).Cycles, "the edit needs no cycle")
	assert.Equal(t, 1, box.count("builds-lib"), "built once at start, never again")
	assert.Equal(t, 1, box.count("app"))
}

func TestOwnInputsRestartARowFourServer(t *testing.T) {
	box := newSandbox(t, `{"persistent": true, "rerunDependencies": false, "restart": "swap", "inputs": ["src/**"], "stopGraceMs": 500}`, nil)
	eventually(t, func() bool { return box.count("app") == 1 }, "app starts")

	box.edit(t, "apps/app/src/b.txt", "b changed\n")
	eventually(t, func() bool { return box.count("app") == 2 }, "its own input restarts it")
}

func TestAFailedBuildKeepsTheOldServerWithSwap(t *testing.T) {
	box := newSandbox(t, swap, nil)
	eventually(t, func() bool { return box.count("app") == 1 }, "app starts")
	box.edit(t, "packages/lib/package.json", `{"name": "@x/lib", "scripts": {"build:no-check": "exit 1"}}`)

	eventually(t, func() bool { return box.status(t).CyclesDone >= 1 }, "the cycle finished")
	assert.Equal(t, 1, box.count("app"), "the old process keeps running")
	assert.Equal(t, "running", box.status(t).Tasks[0].State)
}

func TestRestartRequest(t *testing.T) {
	box := newSandbox(t, `{"persistent": true, "dependsOn": ["build:no-check"], "stopGraceMs": 500}`, nil)
	eventually(t, func() bool { return box.count("app") == 1 }, "app starts")
	require.NoError(t, RequestRestart(box.root, "@x/app#dev"))
	assert.Error(t, RequestRestart(box.root, "@x/app#build:no-check"), "only persistent tasks restart")

	eventually(t, func() bool { return box.count("app") == 2 }, "rav restart restarts even a restart: false task")
}

func TestABurstOfEditsIsOneCycle(t *testing.T) {
	clock := clockwork.NewFakeClock()
	box := newSandbox(t, swap, clock)
	eventually(t, func() bool { return box.count("app") == 1 }, "app starts")
	for index := range 30 {
		box.edit(t, "packages/lib/src/a.txt", strings.Repeat("x", index+1)+"\n")
	}
	eventually(t, func() bool { return len(box.fake.Events()) == 0 }, "every event is read")
	require.NoError(t, clock.BlockUntilContext(context.Background(), 1)) // the debounce timer
	clock.Advance(time.Second)

	eventually(t, func() bool { return box.count("app") == 2 }, "one restart")
	// The server's first output can land before the watch rewrites watch.json.
	eventually(t, func() bool { return box.status(t).CyclesDone == 1 }, "the cycle finished")
	// With a fake clock, another cycle needs another Advance: none can come.
	assert.Equal(t, 1, box.status(t).Cycles)
	assert.Equal(t, 2, box.count("app"))
}
