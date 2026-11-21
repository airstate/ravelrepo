package supervisor

import (
	"os/exec"
	"testing"
	"time"
)

// A process that leaves the group (setsid) and keeps stdout open must not
// keep Done, and so Stop, waiting for as long as it lives.
func TestAProcessThatLeftTheGroupDoesNotHoldDone(t *testing.T) {
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("needs perl for setsid")
	}
	script := `perl -MPOSIX -e 'POSIX::setsid(); sleep 9' & echo leader-done`
	t.Cleanup(func() { _ = exec.Command("pkill", "-f", "POSIX::setsid\\(\\); sleep 9").Run() })
	process, err := Start(Spec{Script: script, Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-process.Done():
	case <-time.After(7 * time.Second):
		t.Fatal("Done waited for a process outside the group")
	}
}
