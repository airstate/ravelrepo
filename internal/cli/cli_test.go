package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/diag"
	"github.com/social-square/ravel/internal/fixture"
	"github.com/social-square/ravel/internal/groups"
	"github.com/social-square/ravel/internal/lock"
	"github.com/social-square/ravel/internal/state"
	"github.com/social-square/ravel/internal/supervisor"
)

func sampleWorkspace(t *testing.T) string {
	t.Helper()
	t.Setenv("RAVEL_CACHE_DIR", t.TempDir())
	t.Setenv("RAVEL_OUTPUT", "")
	return fixture.Write(t, fixture.Workspace{
		Config: `{"tasks": {"build": {"dependsOn": ["^build"], "outputs": ["dist/**"]}, "dev": {"persistent": true, "dependsOn": ["build"]}}}`,
		Files:  map[string]string{".gitignore": "dist/\n.ravel/\n"},
		Packages: []fixture.Package{
			{Name: "@x/lib", Dir: "packages/lib", Scripts: map[string]string{"build": "mkdir -p dist && cp src/* dist/"}, Files: map[string]string{"src/a.txt": "a\n"}},
			{Name: "@x/app", Dir: "apps/app", Deps: []string{"@x/lib"}, Scripts: map[string]string{"build": "mkdir -p dist && echo b > dist/b", "dev": "sleep 60"}},
		},
	})
}

func rav(t *testing.T, root string, args ...string) (string, string, diag.ExitCode) {
	t.Helper()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	code := executeIn(context.Background(), root, args, stdout, stderr)
	return stdout.String(), stderr.String(), code
}

// document parses stdout as exactly one JSON document.
func document(t *testing.T, stdout string) map[string]any {
	t.Helper()
	parsed := map[string]any{}
	require.NoError(t, json.Unmarshal([]byte(stdout), &parsed), "stdout is one JSON document: %q", stdout)
	return parsed
}

func TestEveryOneShotCommandPrintsOneJSONDocument(t *testing.T) {
	root := sampleWorkspace(t)
	_, _, code := rav(t, root, "run", "build", "--filter=@x/app...", "--json")
	require.Equal(t, diag.ExitOK, code)
	cases := map[string][]string{
		"ravel/ls@1":     {"ls"},
		"ravel/plan@1":   {"run", "build", "--dry"},
		"ravel/why@1":    {"why", "@x/app#build"},
		"ravel/graph@1":  {"graph", "dev", "--filter=@x/app"},
		"ravel/cache@1":  {"cache", "path"},
		"ravel/status@1": {"status"},
		"ravel/clean@1":  {"clean"},
	}
	for schema, args := range cases {
		stdout, _, code := rav(t, root, append(args, "--json")...)
		assert.Equal(t, diag.ExitOK, code, args)
		assert.Equal(t, schema, document(t, stdout)["schema"], args)
	}
}

func TestRunEmitsOnlyNDJSONOnStdout(t *testing.T) {
	root := sampleWorkspace(t)
	stdout, _, code := rav(t, root, "run", "build", "--json")
	require.Equal(t, diag.ExitOK, code)
	for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
		event := map[string]any{}
		require.NoError(t, json.Unmarshal([]byte(line), &event), line)
		assert.NotEmpty(t, event["type"])
	}
}

func TestWhyNamesTheDecidingFact(t *testing.T) {
	root := sampleWorkspace(t)
	rav(t, root, "run", "build")
	stdout, _, _ := rav(t, root, "why", "@x/lib#build")
	assert.Contains(t, stdout, "@x/lib#build: ran ← output dist/** is missing")

	rav(t, root, "run", "build")
	stdout, _, _ = rav(t, root, "why", "@x/lib#build")
	assert.Contains(t, stdout, "stat-skip")
}

func TestWhyWithoutARecordSuggestsTheRun(t *testing.T) {
	root := sampleWorkspace(t)
	stdout, _, code := rav(t, root, "why", "@x/lib#build", "--json")
	assert.Equal(t, diag.ExitUsage, code)
	failure := document(t, stdout)["error"].(map[string]any)
	assert.Equal(t, string(diag.CodeTaskNotFound), failure["code"])
	assert.Contains(t, failure["suggestion"], "rav run build --filter=@x/lib")
}

func TestGraphShowsWhatEachTaskWaitsFor(t *testing.T) {
	root := sampleWorkspace(t)
	stdout, _, _ := rav(t, root, "graph", "dev", "--filter=@x/app")
	assert.Equal(t, "@x/app#dev (persistent)\n  @x/app#build\n    @x/lib#build\n", stdout)
}

func TestRestartWithoutAWatchSaysHowToStartOne(t *testing.T) {
	root := sampleWorkspace(t)
	_, stderr, code := rav(t, root, "restart", "app#dev")
	assert.Equal(t, diag.ExitEnvironment, code)
	assert.Contains(t, stderr, "no watch is running")
}

func TestCacheClearEmptiesTheSharedCache(t *testing.T) {
	root := sampleWorkspace(t)
	rav(t, root, "run", "build")
	stdout, _, _ := rav(t, root, "cache", "path", "--json")
	assert.EqualValues(t, 2, document(t, stdout)["entries"])
	stdout, _, _ = rav(t, root, "cache", "clear", "--json")
	assert.EqualValues(t, 0, document(t, stdout)["entries"])
	assert.EqualValues(t, 2, document(t, stdout)["deleted"])
}

func TestCleanStopsOnlyGroupsWhoseRavelIsGone(t *testing.T) {
	root := sampleWorkspace(t)
	dir := state.Open(root).GroupsDir()
	orphan := startGroup(t)
	owned := startGroup(t)
	groups.Track(dir, "orphan", orphan.Process.Pid, make(chan struct{}))
	groups.Track(dir, "owned", owned.Process.Pid, make(chan struct{}))
	path := dir + "/" + strconv.Itoa(orphan.Process.Pid) + ".json"
	dead := groups.Record{}
	require.NoError(t, lock.ReadJSON(path, &dead))
	dead.OwnerPid, dead.OwnerStartMs = 999999, 1 // a ravel that no longer exists
	require.NoError(t, lock.WriteJSON(path, dead))

	stdout, _, code := rav(t, root, "clean", "--grace", "200ms", "--json")
	require.Equal(t, diag.ExitOK, code)
	stopped := document(t, stdout)["stopped"].([]any)
	require.Len(t, stopped, 1)
	assert.EqualValues(t, orphan.Process.Pid, stopped[0].(map[string]any)["pgid"])
	assert.Eventually(t, func() bool { return !supervisor.GroupRunning(orphan.Process.Pid) }, 5*time.Second, 20*time.Millisecond)
	assert.True(t, supervisor.GroupRunning(owned.Process.Pid), "a live ravel's group is never touched")
}

func startGroup(t *testing.T) *exec.Cmd {
	t.Helper()
	command := exec.Command("sh", "-c", "sleep 60 & wait")
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	require.NoError(t, command.Start())
	go func() { _ = command.Wait() }()
	t.Cleanup(func() { _ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL) })
	return command
}

func TestDebouncePrecedence(t *testing.T) {
	root := sampleWorkspace(t)
	_, cfg, err := (&App{Dir: root}).Workspace()
	require.NoError(t, err)
	fromConfig := 50
	cfg.Watch.DebounceMs = &fromConfig
	got, _ := debounceFor(0, false, cfg)
	assert.Equal(t, 50*time.Millisecond, got)
	t.Setenv("RAVEL_DEBOUNCE_MS", "70")
	got, _ = debounceFor(0, false, cfg)
	assert.Equal(t, 70*time.Millisecond, got)
	got, _ = debounceFor(0, true, cfg)
	assert.Equal(t, time.Duration(0), got, "an explicit --debounce 0 wins")
}

func TestUsageErrorsInJSONModePrintAnErrorDocument(t *testing.T) {
	root := sampleWorkspace(t)
	for _, args := range [][]string{{"run", "--json"}, {"run", "--json", "--bogus", "build"}, {"run", "--output", "json", "--bogus", "build"}} {
		stdout, _, code := rav(t, root, args...)
		assert.Equal(t, diag.ExitUsage, code, args)
		assert.Equal(t, "ravel/error@1", document(t, stdout)["schema"], args)
	}
	t.Setenv("RAVEL_OUTPUT", "json")
	stdout, _, _ := rav(t, root, "run", "--bogus", "build")
	assert.Equal(t, "ravel/error@1", document(t, stdout)["schema"])
}

func TestAnInternalErrorExitsThreeWithItsCause(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file with mode 000")
	}
	root := sampleWorkspace(t)
	locked := filepath.Join(root, "packages/lib/src/locked.txt")
	require.NoError(t, os.WriteFile(locked, []byte("x"), 0o000))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o644) })

	stdout, _, code := rav(t, root, "run", "build", "--filter=@x/lib", "--json")
	assert.Equal(t, diag.ExitEnvironment, code)
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	failure := document(t, lines[len(lines)-1])["error"].(map[string]any)
	assert.Equal(t, string(diag.CodeInternal), failure["code"])
	assert.NotContains(t, failure, "suggestion", "no empty log path")
}

func TestARunPrunesTheCacheToItsLimit(t *testing.T) {
	root := fixture.Write(t, fixture.Workspace{
		Config:   `{"tasks": {"build": {"outputs": ["dist/**"]}}, "cache": {"maxSizeMB": 1}}`,
		Files:    map[string]string{".gitignore": "dist/\n.ravel/\n"},
		Packages: []fixture.Package{{Name: "@x/big", Dir: "packages/big", Scripts: map[string]string{"build": "mkdir -p dist && head -c 600000 /dev/urandom > dist/blob"}, Files: map[string]string{"src/a.txt": "1"}}},
	})
	t.Setenv("RAVEL_CACHE_DIR", t.TempDir())
	rav(t, root, "run", "build")
	fixture.File(t, root, "packages/big/src/a.txt", "2")
	rav(t, root, "run", "build")

	stdout, _, _ := rav(t, root, "cache", "path", "--json")
	assert.EqualValues(t, 1, document(t, stdout)["entries"], "two 600 KB entries exceed 1 MB: the older one goes")
}
