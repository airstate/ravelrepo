// Package e2e drives the real rav binary against generated workspaces whose
// scripts are plain sh, so it runs on every platform ravel supports, with
// the real file watcher.
package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/fixture"
)

var binary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "ravel-e2e-")
	if err != nil {
		panic(err)
	}
	binary = filepath.Join(dir, "rav")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", binary, "../../cmd/ravel")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		panic("build rav: " + err.Error())
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// server is a persistent task that claims a "port" (a directory: a second
// copy fails as a second listener would with EADDRINUSE) and records each
// start.
func server(marks, name string) string {
	port, starts := filepath.Join(marks, "port-"+name), filepath.Join(marks, "starts-"+name)
	return "mkdir " + port + " 2>/dev/null || { echo EADDRINUSE; exit 1; }; echo up >> " + starts +
		"; trap 'rmdir " + port + "; exit 0' INT TERM; while true; do sleep 0.05; done"
}

func build(marks, name string) string {
	return "mkdir -p dist && cat src/* > dist/out && echo x >> " + filepath.Join(marks, "builds-"+name)
}

const config = `{"tasks": {
	"build": {"dependsOn": ["^build"], "outputs": ["dist/**"]},
	"dev": {"persistent": true, "dependsOn": ["build"], "restart": "swap", "stopGraceMs": 2000},
	// row 2: rebuilt, never restarted (a server that watches dist itself)
	"@x/nodewatch#dev": {"persistent": true, "dependsOn": ["build"], "stopGraceMs": 2000},
	// row 3: next dev
	"@x/web#dev": {"persistent": true, "rerunDependencies": false, "stopGraceMs": 2000},
	// row 4: run from source
	"@x/srcserver#dev": {"persistent": true, "rerunDependencies": false, "restart": "swap", "inputs": ["src/**"], "stopGraceMs": 2000}
}}`

type sandbox struct {
	root, marks, cache string
}

func newSandbox(t *testing.T) *sandbox {
	t.Helper()
	box := &sandbox{root: t.TempDir(), marks: t.TempDir(), cache: t.TempDir()}
	box.write(t, box.root)
	return box
}

func (box *sandbox) write(t *testing.T, root string) {
	files := func(content string) map[string]string { return map[string]string{"src/a.txt": content} }
	fixture.WriteAt(t, root, fixture.Workspace{Config: config, Files: map[string]string{".gitignore": "dist/\n.ravel/\n"}, Packages: []fixture.Package{
		{Name: "@x/lib", Dir: "packages/lib", Scripts: map[string]string{"build": build(box.marks, "lib")}, Files: files("lib\n")},
		{Name: "@x/api", Dir: "apps/api", Deps: []string{"@x/lib"}, Scripts: map[string]string{"build": build(box.marks, "api"), "dev": server(box.marks, "api")}, Files: files("api\n")},
		// Depends on api but is never selected: it must never start.
		{Name: "@x/companion", Dir: "apps/companion", Deps: []string{"@x/api"}, Scripts: map[string]string{"build": build(box.marks, "companion"), "dev": server(box.marks, "companion")}, Files: files("c\n")},
		{Name: "@x/nodewatch", Dir: "apps/nodewatch", Deps: []string{"@x/lib"}, Scripts: map[string]string{"build": build(box.marks, "nodewatch"), "dev": server(box.marks, "nodewatch")}, Files: files("n\n")},
		{Name: "@x/web", Dir: "apps/web", Deps: []string{"@x/lib"}, Scripts: map[string]string{"dev": server(box.marks, "web")}, Files: files("w\n")},
		{Name: "@x/srcserver", Dir: "apps/srcserver", Scripts: map[string]string{"dev": server(box.marks, "srcserver")}, Files: files("s\n")},
	}})
}

func (box *sandbox) command(dir string, args ...string) *exec.Cmd {
	command := exec.Command(binary, args...)
	command.Dir = dir
	command.Env = append(os.Environ(), "RAVEL_CACHE_DIR="+box.cache, "RAVEL_DEBOUNCE_MS=50", "RAVEL_OUTPUT=", "NO_COLOR=1")
	return command
}

// outcomes runs rav run --json and returns each task's outcome.
func (box *sandbox) outcomes(t *testing.T, dir string, args ...string) map[string]string {
	t.Helper()
	stdout := &bytes.Buffer{}
	command := box.command(dir, append([]string{"run", "--json"}, args...)...)
	command.Stdout = stdout
	require.NoError(t, command.Run())
	found := map[string]string{}
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		event := map[string]any{}
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &event))
		if event["type"] == "task_finished" {
			found[event["task"].(string)] = event["result"].(string)
		}
	}
	return found
}

func (box *sandbox) count(name string) int {
	content, _ := os.ReadFile(filepath.Join(box.marks, name))
	return strings.Count(string(content), "\n")
}

func (box *sandbox) edit(t *testing.T, rel, content string) {
	t.Helper()
	// An atomic save, as editors do: write aside, then rename over.
	path := filepath.Join(box.root, rel)
	require.NoError(t, os.WriteFile(path+".tmp", []byte(content), 0o644))
	require.NoError(t, os.Rename(path+".tmp", path))
}

func eventually(t *testing.T, condition func() bool, message string) {
	t.Helper()
	require.Eventually(t, condition, 30*time.Second, 20*time.Millisecond, message)
}

func TestSkipPaths(t *testing.T) {
	box := newSandbox(t)
	require.Equal(t, "ran", box.outcomes(t, box.root, "build", "--filter=@x/api...")["@x/api#build"])
	require.Equal(t, "stat-skip", box.outcomes(t, box.root, "build", "--filter=@x/api...")["@x/api#build"])

	future := time.Now().Add(2 * time.Second)
	require.NoError(t, os.Chtimes(filepath.Join(box.root, "packages/lib/src/a.txt"), future, future))
	results := box.outcomes(t, box.root, "build", "--filter=@x/api...")
	require.Equal(t, "hash-skip", results["@x/lib#build"], "touched, same content")
	require.Equal(t, "stat-skip", results["@x/api#build"])

	box.edit(t, "packages/lib/src/a.txt", "lib changed\n")
	results = box.outcomes(t, box.root, "build", "--filter=@x/api...")
	require.Equal(t, "ran", results["@x/lib#build"])
	require.Equal(t, "ran", results["@x/api#build"], "its dependency's hash changed")
}

func TestASecondCheckoutRestoresFromTheSharedCache(t *testing.T) {
	box := newSandbox(t)
	box.outcomes(t, box.root, "build", "--filter=@x/api...")
	other := t.TempDir()
	box.write(t, other)
	results := box.outcomes(t, other, "build", "--filter=@x/api...")
	require.Equal(t, "restored", results["@x/lib#build"])
	require.Equal(t, "restored", results["@x/api#build"])
	restored, err := os.ReadFile(filepath.Join(other, "apps/api/dist/out"))
	require.NoError(t, err)
	require.Equal(t, "api\n", string(restored))
}

// watching starts rav watch and stops it with SIGTERM at the end.
func (box *sandbox) watching(t *testing.T, filters ...string) *exec.Cmd {
	t.Helper()
	args := []string{"watch", "dev"}
	for _, filter := range filters {
		args = append(args, "--filter="+filter)
	}
	command := box.command(box.root, args...)
	log := &bytes.Buffer{}
	command.Stdout, command.Stderr = log, log
	require.NoError(t, command.Start())
	t.Cleanup(func() {
		_ = command.Process.Signal(os.Interrupt)
		_ = command.Wait()
		if t.Failed() {
			t.Logf("watch output:\n%s", log.String())
		}
	})
	return command
}

func TestWatchFollowsEachTasksConfiguration(t *testing.T) {
	box := newSandbox(t)
	box.watching(t, "@x/api...", "@x/nodewatch", "@x/web", "@x/srcserver")
	for _, name := range []string{"api", "nodewatch", "web", "srcserver"} {
		eventually(t, func() bool { return box.count("starts-"+name) == 1 }, name+" starts")
	}
	// ravel adds every watch before it starts any server.

	box.edit(t, "packages/lib/src/a.txt", "lib changed\n")
	eventually(t, func() bool { return box.count("starts-api") == 2 }, "row 1: a dependency change restarts api")
	eventually(t, func() bool { return box.count("builds-nodewatch") == 2 }, "row 2: nodewatch's build re-runs")

	box.edit(t, "apps/srcserver/src/a.txt", "s changed\n")
	eventually(t, func() bool { return box.count("starts-srcserver") == 2 }, "row 4: its own input restarts it")
	eventually(t, func() bool { return box.cyclesDone(t) >= 2 }, "both cycles finished")
	require.Equal(t, 1, box.count("starts-nodewatch"), "row 2: restart: false")
	require.Equal(t, 1, box.count("starts-web"), "row 3: never rebuilt for, never restarted")
	require.Zero(t, box.count("starts-companion"), "a dependent outside the graph never starts")
	require.Zero(t, box.count("builds-companion"))
}

func TestSIGTERMStopsEveryGroupAndExits143(t *testing.T) {
	box := newSandbox(t)
	command := box.command(box.root, "watch", "dev", "--filter=@x/api...")
	require.NoError(t, command.Start())
	eventually(t, func() bool { return box.count("starts-api") == 1 }, "api starts")

	require.NoError(t, command.Process.Signal(os.Signal(sigterm)))
	err := command.Wait()
	exit := &exec.ExitError{}
	require.ErrorAs(t, err, &exit)
	require.Equal(t, 143, exit.ExitCode())
	_, statErr := os.Stat(filepath.Join(box.marks, "port-api"))
	require.True(t, os.IsNotExist(statErr), "the server shut down cleanly and released its port")
}

func TestAKilledRavelLeavesNoTaskRunning(t *testing.T) {
	box := newSandbox(t)
	command := box.command(box.root, "watch", "dev", "--filter=@x/api...")
	require.NoError(t, command.Start())
	eventually(t, func() bool { return box.count("starts-api") == 1 }, "api starts")
	// The server can start before ravel records its group; a kill in between
	// would leave nothing for rav clean to find.
	eventually(t, func() bool {
		entries, _ := os.ReadDir(filepath.Join(box.root, ".ravel", runtime.GOOS+"-"+runtime.GOARCH, "groups"))
		return len(entries) > 0
	}, "the group is recorded")
	require.NoError(t, command.Process.Kill())
	_ = command.Wait()

	if runtime.GOOS != "linux" {
		// No Pdeathsig: the group outlives ravel until rav clean stops it.
		clean := box.command(box.root, "clean", "--grace", "2s")
		output, err := clean.CombinedOutput()
		require.NoError(t, err, string(output))
		require.Contains(t, string(output), "@x/api#dev")
	}
	eventually(t, func() bool { return !groupRuns(box.marks) }, "no server process is left")
}

// cyclesDone asks the running watch how many cycles it has finished.
func (box *sandbox) cyclesDone(t *testing.T) int {
	t.Helper()
	output, err := box.command(box.root, "status", "--json").Output()
	if err != nil {
		return 0
	}
	document := struct {
		Watch struct {
			CyclesDone int `json:"cyclesDone"`
		} `json:"watch"`
	}{}
	if json.Unmarshal(output, &document) != nil {
		return 0
	}
	return document.Watch.CyclesDone
}
