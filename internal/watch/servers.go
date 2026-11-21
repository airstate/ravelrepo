package watch

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/social-square/ravel/internal/config"
	"github.com/social-square/ravel/internal/graph"
	"github.com/social-square/ravel/internal/groups"
	"github.com/social-square/ravel/internal/runner"
	"github.com/social-square/ravel/internal/supervisor"
)

// server is one persistent task. Only the engine's loop touches it, so a
// stop and a start for one task can never overlap.
type server struct {
	node        *graph.Node
	process     *supervisor.Process
	state       string // running, stopped, exited, failed-deps
	startedAt   time.Time
	lastRestart *Event
	lastError   *Event
	expected    bool // the current process is being stopped on purpose
}

// Event is a dated message in watch.json.
type Event struct {
	At      time.Time `json:"at"`
	Message string    `json:"message"`
}

type exited struct {
	id      string
	process *supervisor.Process
}

func (engine *Engine) startServer(srv *server) {
	if srv.process != nil {
		return
	}
	// Listed before the process exists: a server can answer before ravel
	// records it, and rav restart must already know the task by then.
	engine.publishStatus()
	process, err := supervisor.Start(supervisor.Spec{
		Script: srv.node.Script,
		Dir:    filepath.Join(engine.Root, filepath.FromSlash(srv.node.Package.Dir)),
		Env:    engine.taskEnv(srv.node),
		OnLine: func(stream supervisor.Stream, line string) { engine.reporter.TaskLine(srv.node.ID, stream, line) },
	})
	if err != nil {
		srv.state = "exited"
		srv.lastError = &Event{At: engine.Clock.Now(), Message: err.Error()}
		engine.say(srv.node.ID, "✗ could not start: %v", err)
		return
	}
	srv.process, srv.state, srv.startedAt, srv.expected = process, "running", engine.Clock.Now(), false
	groups.Track(engine.Store.GroupsDir(), srv.node.ID, process.Pgid, process.Done())
	engine.publishStatus()
	go func() {
		<-process.Done()
		engine.exits <- exited{id: srv.node.ID, process: process}
	}()
}

// stopServer stops the task's whole process group and waits until it is
// empty, so the next start never meets EADDRINUSE from its predecessor.
func (engine *Engine) stopServer(srv *server) {
	if srv.process == nil {
		return
	}
	srv.expected = true
	srv.process.Stop(time.Duration(srv.node.Def.StopGrace()) * time.Millisecond)
	srv.process = nil
	srv.state = "stopped"
}

func (engine *Engine) restartServer(srv *server, cause string) {
	started := engine.Clock.Now()
	engine.stopServer(srv)
	engine.startServer(srv)
	srv.lastRestart = &Event{At: started, Message: cause}
	engine.announceRestart(srv.node.ID, cause, engine.Clock.Since(started))
	engine.publishStatus()
}

// onExit handles a process that ended. A task that exits on its own is
// reported and never loop-restarted.
func (engine *Engine) onExit(ended exited) {
	srv, ok := engine.servers[ended.id]
	if !ok || srv.process != ended.process {
		return // a process we already replaced
	}
	srv.process = nil
	if srv.expected {
		return
	}
	srv.state = "exited"
	message := fmt.Sprintf("exited with code %d", ended.process.ExitCode())
	srv.lastError = &Event{At: engine.Clock.Now(), Message: message}
	engine.say(ended.id, "✗ %s; it starts again on its next restart (or rav restart %s)", message, ended.id)
	if engine.Printer.JSON() {
		_ = engine.Printer.Event("persistent_exited", map[string]any{"task": ended.id, "code": ended.process.ExitCode()})
	}
	engine.publishStatus()
}

func (engine *Engine) stopAllServers() {
	done := make(chan struct{}, len(engine.servers))
	for _, srv := range engine.servers {
		go func() {
			engine.stopServer(srv)
			done <- struct{}{}
		}()
	}
	for range engine.servers {
		<-done
	}
}

// restartable reports whether a persistent task's configuration lets ravel
// restart it at all.
func restartable(def config.Task) bool { return def.Restart != config.RestartNever }

func (engine *Engine) taskEnv(node *graph.Node) []string {
	return runner.TaskEnv(engine.Root, node.Package.Dir, engine.Environ, engine.Options.ForceColor)
}
