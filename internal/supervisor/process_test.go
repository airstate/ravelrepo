package supervisor

import (
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type collected struct {
	mutex sync.Mutex
	lines []string
}

func (c *collected) add(stream Stream, line string) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.lines = append(c.lines, string(stream)+":"+line)
}

func (c *collected) all() []string {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return append([]string{}, c.lines...)
}

func run(t *testing.T, script string) (*Process, *collected) {
	t.Helper()
	output := &collected{}
	process, err := Start(Spec{Script: script, Dir: t.TempDir(), Env: os.Environ(), OnLine: output.add})
	require.NoError(t, err)
	return process, output
}

func waitDone(t *testing.T, process *Process) {
	t.Helper()
	select {
	case <-process.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("process did not finish")
	}
}

func TestCapturesOutputAndExitCode(t *testing.T) {
	process, output := run(t, "echo out; echo err >&2; exit 3")
	waitDone(t, process)

	assert.Equal(t, 3, process.ExitCode())
	assert.ElementsMatch(t, []string{"stdout:out", "stderr:err"}, output.all())
}

func TestStdinIsDevNull(t *testing.T) {
	process, output := run(t, `read line; echo "read:[$line] status:$?"`)
	waitDone(t, process)
	assert.Equal(t, []string{"stdout:read:[] status:1"}, output.all())
}

func TestEachTaskGetsItsOwnGroup(t *testing.T) {
	process, _ := run(t, "sleep 5")
	defer process.Stop(time.Second)

	pgid, err := syscall.Getpgid(process.Pgid)
	require.NoError(t, err)
	assert.Equal(t, process.Pgid, pgid)
	assert.NotEqual(t, syscall.Getpgrp(), pgid)
}

func TestStopReachesBackgroundGrandchildrenThatIgnoreSIGINT(t *testing.T) {
	// sh starts background jobs with SIGINT ignored, so only the SIGKILL
	// step can end them.
	process, _ := run(t, "sleep 300 & sleep 300 & wait")
	time.Sleep(100 * time.Millisecond)

	started := time.Now()
	process.Stop(300 * time.Millisecond)

	assert.False(t, signalReachesGroup(process.Pgid), "no member of the group is left")
	assert.Less(t, time.Since(started), 5*time.Second)
}

func TestStopEndsACleanServerWithSIGINT(t *testing.T) {
	process, output := run(t, `trap 'echo stopping; exit 0' INT; echo ready; while true; do sleep 0.05; done`)
	require.Eventually(t, func() bool { return len(output.all()) > 0 }, 5*time.Second, 10*time.Millisecond)

	process.Stop(5 * time.Second)
	assert.Contains(t, output.all(), "stdout:stopping")
	assert.Equal(t, 0, process.ExitCode())
}

func TestDoneWaitsForTheWholeGroup(t *testing.T) {
	// The leader exits at once; its background child keeps the group alive.
	process, _ := run(t, "(sleep 0.4; echo late) & echo early")
	started := time.Now()
	waitDone(t, process)

	assert.GreaterOrEqual(t, time.Since(started), 300*time.Millisecond)
	assert.False(t, signalReachesGroup(process.Pgid))
}

func TestStopAfterExitIsHarmless(t *testing.T) {
	process, _ := run(t, "true")
	waitDone(t, process)
	process.Stop(time.Second)
	process.Signal(syscall.SIGTERM)
}

func TestLongLinesAreKept(t *testing.T) {
	process, output := run(t, "head -c 200000 /dev/zero | tr '\\0' 'x'; echo")
	waitDone(t, process)
	lines := output.all()
	require.Len(t, lines, 1)
	assert.Equal(t, 200000, len(strings.TrimPrefix(lines[0], "stdout:")))
}
