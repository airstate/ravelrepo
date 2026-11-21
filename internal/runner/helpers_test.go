package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/cache"
	"github.com/social-square/ravel/internal/config"
	"github.com/social-square/ravel/internal/filter"
	"github.com/social-square/ravel/internal/fixture"
	"github.com/social-square/ravel/internal/graph"
	"github.com/social-square/ravel/internal/state"
	"github.com/social-square/ravel/internal/supervisor"
	"github.com/social-square/ravel/internal/workspace"
)

// recorder is a Reporter that keeps everything.
type recorder struct {
	mutex    sync.Mutex
	started  []string
	lines    []string
	finished []Result
}

func (r *recorder) TaskStarted(task, _ string) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.started = append(r.started, task)
}

func (r *recorder) TaskLine(task string, _ supervisor.Stream, line string) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.lines = append(r.lines, task+": "+line)
}

func (r *recorder) TaskFinished(result Result) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.finished = append(r.finished, result)
}

// build writes dist/out.txt from src and counts its runs in a file outside
// the package, so a test can tell a real run from a skip or a restore.
func buildScript(counter string) string {
	return "mkdir -p dist && cat src/* > dist/out.txt && echo built && echo x >> " + counter
}

const twoPackageConfig = `{"tasks": {
	"build": {"dependsOn": ["^build"], "outputs": ["dist/**"]},
	"build:no-check": {"dependsOn": ["^build:no-check"], "outputs": ["dist/**"]},
	"test": {"cache": false},
	"dev": {"persistent": true, "dependsOn": ["build"], "stopGraceMs": 200}
}}`

type sandbox struct {
	root     string
	cacheDir string
	counters string
}

func newSandbox(t *testing.T, cacheDir string, scripts map[string]map[string]string) sandbox {
	t.Helper()
	counters := t.TempDir()
	box := sandbox{root: t.TempDir(), cacheDir: cacheDir, counters: counters}
	writeSandbox(t, box, scripts)
	return box
}

func writeSandbox(t *testing.T, box sandbox, scripts map[string]map[string]string) {
	packages := []fixture.Package{
		{Name: "@x/lib", Dir: "packages/lib", Scripts: scripts["lib"], Files: map[string]string{"src/a.txt": "lib-a\n"}},
		{Name: "@x/app", Dir: "apps/app", Deps: []string{"@x/lib"}, Scripts: scripts["app"], Files: map[string]string{"src/b.txt": "app-b\n"}},
	}
	fixture.WriteAt(t, box.root, fixture.Workspace{Config: twoPackageConfig, Packages: packages, Files: map[string]string{".gitignore": "dist/\n.ravel/\n"}})
}

func defaultScripts(box sandbox) map[string]map[string]string {
	return map[string]map[string]string{
		"lib": {"build": buildScript(filepath.Join(box.counters, "lib")), "test": "echo testing", "build:no-check": "mkdir -p dist && echo nocheck > dist/out.txt"},
		"app": {"build": buildScript(filepath.Join(box.counters, "app")), "test": "echo testing"},
	}
}

func (box sandbox) runs(t *testing.T, name string) int {
	content, err := os.ReadFile(filepath.Join(box.counters, name))
	if os.IsNotExist(err) {
		return 0
	}
	require.NoError(t, err)
	return strings.Count(string(content), "x")
}

func (box sandbox) run(t *testing.T, tasks []string, filters []string, options Options) (map[string]Result, *recorder) {
	t.Helper()
	ws, err := workspace.Load(box.root)
	require.NoError(t, err)
	cfg, err := config.Load(filepath.Join(box.root, "ravel.json"))
	require.NoError(t, err)
	names, err := filter.Select(ws, filters)
	require.NoError(t, err)
	built, err := graph.Build(ws, cfg, tasks, names, false)
	require.NoError(t, err)
	reporter := &recorder{}
	engine := &Engine{
		Root: box.root, WS: ws, Config: cfg, Graph: built, Store: state.Open(box.root),
		Reporter: reporter, Environ: os.Environ(), Options: options,
	}
	if box.cacheDir != "" {
		engine.Cache = &cache.Cache{Dir: box.cacheDir}
	}
	results, err := engine.Run(context.Background())
	require.NoError(t, err)
	byTask := map[string]Result{}
	for _, result := range results {
		byTask[result.Task] = result
	}
	return byTask, reporter
}

func newDefaultSandbox(t *testing.T, cacheDir string) sandbox {
	box := newSandbox(t, cacheDir, nil)
	writeSandbox(t, box, defaultScripts(box))
	return box
}

func statePath(box sandbox, task string) (string, bool) {
	stamp, ok := state.Open(box.root).ReadStamp(task)
	return stamp.Hash, ok
}
