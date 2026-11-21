package supervisor

import (
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// Spec describes one task process.
type Spec struct {
	Script string   // run as sh -c '<script>'
	Dir    string   // working directory
	Env    []string // full environment
	OnLine func(stream Stream, line string)
}

// Process is a running task and its process group.
type Process struct {
	Pgid int

	done     chan struct{}
	exitCode int
	exitErr  error

	stopOnce sync.Once
}

// groupPollInterval is how often a draining group is checked.
const groupPollInterval = 10 * time.Millisecond

// readerQuiet is how long the pipes must be quiet, once the group is empty,
// before the readers stop; readerMax bounds the wait for a process outside
// the group that keeps writing.
const (
	readerQuiet = 2 * time.Second
	readerMax   = 10 * time.Second
)

// Start launches a task in its own process group. stdin is /dev/null: a
// task in a background process group that read the terminal would stop with
// SIGTTIN.
func Start(spec Spec) (*Process, error) {
	stdoutRead, stdoutWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	stderrRead, stderrWrite, err := os.Pipe()
	if err != nil {
		closeAll(stdoutRead, stdoutWrite)
		return nil, err
	}
	cmd := exec.Command("sh", "-c", spec.Script)
	cmd.Dir = spec.Dir
	cmd.Env = spec.Env
	// Passing *os.File (not an io.Writer) means exec starts no copying
	// goroutines, so Wait returns when the leader exits even while a
	// grandchild still holds the pipe open.
	cmd.Stdout, cmd.Stderr = stdoutWrite, stderrWrite
	cmd.SysProcAttr = sysProcAttr()
	if err := start(cmd); err != nil {
		closeAll(stdoutRead, stdoutWrite, stderrRead, stderrWrite)
		return nil, err
	}
	closeAll(stdoutWrite, stderrWrite) // the child holds its own copies

	process := &Process{Pgid: cmd.Process.Pid, done: make(chan struct{})}
	onLine := spec.OnLine
	if onLine == nil {
		onLine = func(Stream, string) {}
	}
	delivery := newLines(2, onLine)
	var readers sync.WaitGroup
	readers.Go(func() { delivery.read(stdoutRead, Stdout); _ = stdoutRead.Close() })
	readers.Go(func() { delivery.read(stderrRead, Stderr); _ = stderrRead.Close() })
	go process.supervise(cmd, &readers, delivery, stdoutRead, stderrRead)
	return process, nil
}

// supervise reaps the leader, then waits until no member of the group is
// left. The order matters: an unreaped zombie leader still belongs to its
// group, so kill(-pgid, 0) would never report the group empty before Wait.
// While any member is alive the kernel keeps the group ID reserved, so the
// later signals cannot reach an unrelated group.
func (process *Process) supervise(cmd *exec.Cmd, readers *sync.WaitGroup, delivery *lines, pipes ...*os.File) {
	waitErr := cmd.Wait()
	for groupAlive(process.Pgid, cmd.Process.Pid) {
		time.Sleep(groupPollInterval)
	}
	// A process that left the group (setsid) can keep the pipes open for as
	// long as it lives. Reading never waits on delivery, so once the pipes
	// have been quiet for readerQuiet, everything the task wrote has been
	// read: the readers get a deadline. readerMax bounds an escaped process
	// that keeps writing.
	emptyAt := time.Now()
	readDone := make(chan struct{})
	go func() { readers.Wait(); close(readDone) }()
	ticker := time.NewTicker(groupPollInterval * 10)
	defer ticker.Stop()
	for waiting := true; waiting; {
		select {
		case <-readDone:
			waiting = false
		case <-ticker.C:
			if delivery.quietFor() > readerQuiet || time.Since(emptyAt) > readerMax {
				for _, pipe := range pipes {
					_ = pipe.SetReadDeadline(time.Now())
				}
				<-readDone
				waiting = false
			}
		}
	}
	<-delivery.drained // every line read is delivered before Done
	process.exitCode = cmd.ProcessState.ExitCode()
	var exitError *exec.ExitError
	if waitErr != nil && !errors.As(waitErr, &exitError) {
		process.exitErr = waitErr
	}
	close(process.done)
}

// Done is closed once the whole group has exited and its output is read.
func (process *Process) Done() <-chan struct{} { return process.done }

// ExitCode is the leader's exit code (-1 when killed by a signal). Valid
// after Done.
func (process *Process) ExitCode() int { return process.exitCode }

// Err is a non-exit failure of Wait. Valid after Done.
func (process *Process) Err() error { return process.exitErr }

// Stop sends SIGINT to the whole group, then SIGKILL after grace, and
// returns once the group is gone. Background jobs that sh started ignore
// SIGINT by POSIX rule, which is why the SIGKILL step is required.
func (process *Process) Stop(grace time.Duration) {
	process.stopOnce.Do(func() {
		process.signal(syscall.SIGINT)
		select {
		case <-process.done:
		case <-time.After(grace):
			process.signal(syscall.SIGKILL)
		}
	})
	<-process.done
}

// Signal sends sig to the whole group while it is alive.
func (process *Process) Signal(sig syscall.Signal) { process.signal(sig) }

func (process *Process) signal(sig syscall.Signal) {
	select {
	case <-process.done:
		return // never signal a group ID after the group is gone
	default:
		_ = syscall.Kill(-process.Pgid, sig)
	}
}

// GroupRunning reports whether any member of the group still runs. On Linux
// a zombie does not count (see groupAlive).
func GroupRunning(pgid int) bool { return groupAlive(pgid, pgid) }

func signalReachesGroup(pgid int) bool {
	err := syscall.Kill(-pgid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func closeAll(files ...*os.File) {
	for _, file := range files {
		_ = file.Close()
	}
}
