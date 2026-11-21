package supervisor

import "syscall"

// sysProcAttr puts the task in its own process group. macOS has no
// Pdeathsig, so a task can outlive a SIGKILLed ravel; the recorded process
// groups let a later run warn about them and rav clean stop them.
func sysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}
