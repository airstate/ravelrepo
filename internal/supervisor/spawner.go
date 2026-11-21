// Package supervisor starts task processes in their own process groups and
// stops them as a group. It is the only place that signals processes.
package supervisor

import (
	"os/exec"
	"runtime"
	"sync"
)

// spawnRequest asks the spawner thread to start one command.
type spawnRequest struct {
	cmd   *exec.Cmd
	reply chan error
}

var (
	spawnOnce  sync.Once
	spawnQueue chan spawnRequest
)

// start runs cmd.Start on one goroutine that stays locked to its OS thread
// for ravel's whole life. On Linux, Pdeathsig fires when the parent
// *thread* exits; Go reuses and retires threads freely, so a child started
// from an arbitrary goroutine could be killed while ravel is still running.
func start(cmd *exec.Cmd) error {
	spawnOnce.Do(func() {
		spawnQueue = make(chan spawnRequest)
		go func() {
			runtime.LockOSThread() // never unlocked: this thread must outlive every child
			for request := range spawnQueue {
				request.reply <- request.cmd.Start()
			}
		}()
	})
	reply := make(chan error, 1)
	spawnQueue <- spawnRequest{cmd: cmd, reply: reply}
	return <-reply
}
