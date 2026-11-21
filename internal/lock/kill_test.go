package lock

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The helper process holds an exclusive lock until it is killed.
func TestHelperHoldLock(t *testing.T) {
	path := os.Getenv("RAVEL_LOCK_HELPER_PATH")
	if path == "" {
		t.Skip("helper process only")
	}
	_, err := AcquireAll(context.Background(), []Request{{path, Exclusive}})
	if err != nil {
		os.Exit(2)
	}
	os.Stdout.WriteString("held\n")
	time.Sleep(time.Hour)
}

func TestKilledHolderReleasesTheLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	helper := exec.Command(os.Args[0], "-test.run=^TestHelperHoldLock$")
	helper.Env = append(os.Environ(), "RAVEL_LOCK_HELPER_PATH="+path)
	stdout, err := helper.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, helper.Start())
	line, err := bufio.NewReader(stdout).ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "held\n", line)
	assert.True(t, IsHeld(path))

	require.NoError(t, helper.Process.Kill()) // SIGKILL: no cleanup runs
	_ = helper.Wait()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	release, err := AcquireAll(ctx, []Request{{path, Exclusive}})
	require.NoError(t, err, "the kernel released the dead holder's lock")
	release()
}
