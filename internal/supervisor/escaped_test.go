package supervisor

import (
	"os/exec"
	"sync"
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

// A slow consumer (a paused terminal, a pipe into less) must delay output,
// never lose it: the task exited, but every line it wrote is delivered.
func TestASlowConsumerLosesNoOutput(t *testing.T) {
	var mutex sync.Mutex
	received := 0
	process, err := Start(Spec{Script: "seq 1 3000", Dir: t.TempDir(), OnLine: func(Stream, string) {
		time.Sleep(2 * time.Millisecond)
		mutex.Lock()
		received++
		mutex.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-process.Done():
	case <-time.After(60 * time.Second):
		t.Fatal("Done never closed")
	}
	mutex.Lock()
	defer mutex.Unlock()
	if received != 3000 {
		t.Fatalf("received %d of 3000 lines", received)
	}
}
