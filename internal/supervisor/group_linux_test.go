package supervisor

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// As PID 1 in a container without an init, ravel inherits the group's
// orphans. A subreaper inherits them the same way, so this test stands in
// for PID 1: the orphan's zombie must not keep the group "alive".
func TestAnOrphanZombieDoesNotHoldTheGroupOpen(t *testing.T) {
	require.NoError(t, unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0))
	t.Cleanup(func() { _ = unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 0, 0, 0, 0) })

	process, _ := run(t, `sh -c "sleep 0.2" & exit 0`)
	select {
	case <-process.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the group never drained: the orphan's zombie was not reaped")
	}
}
