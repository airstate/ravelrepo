package e2e

import (
	"os/exec"
	"syscall"
)

const sigterm = syscall.SIGTERM

// groupRuns reports whether any process still runs a script that names the
// sandbox's marks directory.
func groupRuns(marks string) bool {
	return exec.Command("pgrep", "-f", marks).Run() == nil
}
