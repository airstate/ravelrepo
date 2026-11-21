package supervisor

import "syscall"

// sysProcAttr puts the task in its own process group and asks the kernel to
// SIGKILL its leader if ravel dies, even by SIGKILL. Grandchildren are not
// covered; ravel records process groups so a later run can clean them up.
func sysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}
