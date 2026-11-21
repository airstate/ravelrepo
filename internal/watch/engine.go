package watch

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/jonboulle/clockwork"

	"github.com/social-square/ravel/internal/cache"
	"github.com/social-square/ravel/internal/config"
	"github.com/social-square/ravel/internal/diag"
	"github.com/social-square/ravel/internal/graph"
	"github.com/social-square/ravel/internal/lock"
	"github.com/social-square/ravel/internal/output"
	"github.com/social-square/ravel/internal/runner"
	"github.com/social-square/ravel/internal/state"
	"github.com/social-square/ravel/internal/watch/backend"
	"github.com/social-square/ravel/internal/workspace"
)

// Engine is one rav watch.
type Engine struct {
	Root     string
	Tasks    []string
	Filters  []string
	Store    *state.Store
	Cache    *cache.Cache
	Printer  *output.Printer
	Options  runner.Options
	Environ  []string
	Backend  backend.Backend
	Clock    clockwork.Clock
	Debounce time.Duration

	ws         *workspace.Workspace
	cfg        *config.Config
	graph      *graph.Graph
	tree       *tree
	reporter   *runner.PrinterReporter
	servers    map[string]*server
	hashes     map[string]string // last known hash per non-persistent task
	rerunnable map[string]bool   // non-persistent tasks some rerunDependencies server needs
	dirty      map[string]bool   // non-persistent tasks an event touched
	// changedPaths are the package-relative paths events named since the
	// last cycle, by package directory; the cycle reads them fresh.
	changedPaths map[string]map[string]bool
	ownDirty     map[string]bool // row-4 servers whose own inputs changed
	reload       bool
	exits        chan exited
	restarts     chan string // rav restart, from the control socket
	snapshot     atomic.Pointer[Status]
	cycles       int
	cyclesDone   int
	events       int
	dropped      int
	startedAt    time.Time
}

// Run watches until ctx ends. It holds watch.lock for its whole life.
func (engine *Engine) Run(ctx context.Context) error {
	release, ok, err := lock.TryExclusive(engine.Store.WatchLockPath())
	if err != nil {
		return err
	}
	if !ok {
		return diag.New(diag.CodeWatchRunning, "a watch is already running in this checkout").
			WithSuggestion("rav status shows it; stop it before starting another")
	}
	defer release()
	engine.init()
	closeControl, err := engine.serveControl(ctx)
	if err != nil {
		return err
	}
	defer closeControl()
	if err := engine.load(); err != nil {
		return err
	}
	if err := engine.tree.watch(engine.graph); err != nil {
		return err
	}
	engine.initialCycle(ctx)
	releaseMemory()
	defer func() {
		engine.stopAllServers()
		engine.publishStatus()
	}()
	return engine.loop(ctx)
}

func (engine *Engine) init() {
	if engine.Clock == nil {
		engine.Clock = clockwork.NewRealClock()
	}
	if engine.Debounce < 0 {
		engine.Debounce = time.Duration(config.DefaultDebounceMs) * time.Millisecond
	}
	engine.tree = newTree(engine.Root, engine.Backend)
	engine.servers = map[string]*server{}
	engine.hashes = map[string]string{}
	engine.dirty = map[string]bool{}
	engine.changedPaths = map[string]map[string]bool{}
	engine.ownDirty = map[string]bool{}
	engine.exits = make(chan exited, 64)
	engine.restarts = make(chan string, 16)
	engine.publishStatus()
	engine.startedAt = engine.Clock.Now()
}

func (engine *Engine) loop(ctx context.Context) error {
	var debounce clockwork.Timer
	debounced := func() <-chan time.Time {
		if debounce == nil {
			return nil
		}
		return debounce.Chan()
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case change, ok := <-engine.Backend.Events():
			if !ok {
				return nil
			}
			due := engine.mark(change)
			engine.publishStatus() // eventsSeen and eventsDropped, at once
			if due {
				if debounce == nil {
					debounce = engine.Clock.NewTimer(engine.Debounce)
				} else {
					debounce.Reset(engine.Debounce)
				}
			}
		case <-debounced():
			debounce = nil
			engine.cycle(ctx)
			releaseMemory()
		case ended := <-engine.exits:
			engine.onExit(ended)
		case task := <-engine.restarts:
			if srv, ok := engine.servers[task]; ok {
				engine.restartServer(srv, "rav restart")
			}
		}
	}
}

// mark records what an event dirties. It reports whether a cycle is due.
func (engine *Engine) mark(change backend.Event) bool {
	engine.events++
	if change.Overflow {
		// Lost events can hide new directories and config edits: the reload
		// rescans every package and re-reads the config.
		engine.reload = true
		for id := range engine.rerunnable {
			engine.dirty[id] = true
		}
		for id, srv := range engine.servers {
			if !srv.node.Def.RerunDependenciesOrDefault() && restartable(srv.node.Def) {
				engine.ownDirty[id] = true
			}
		}
		return true
	}
	classified, ok := engine.tree.classify(change.Path)
	if !ok {
		engine.dropped++
		return false
	}
	if classified.config {
		engine.reload = true
		return true
	}
	if engine.changedPaths[classified.pkg.Dir] == nil {
		engine.changedPaths[classified.pkg.Dir] = map[string]bool{}
	}
	for _, rel := range classified.rels {
		engine.changedPaths[classified.pkg.Dir][rel] = true
	}
	due := false
	for id, node := range engine.graph.Nodes {
		if node.Package != classified.pkg {
			continue
		}
		for _, rel := range classified.rels {
			if !touches(node.Def, rel) {
				continue
			}
			switch {
			case node.Def.Persistent && !node.Def.RerunDependenciesOrDefault() && restartable(node.Def):
				engine.ownDirty[id], due = true, true
			case !node.Def.Persistent && engine.rerunnable[id]:
				engine.dirty[id], due = true, true
			}
		}
	}
	if !due {
		engine.dropped++
	}
	return due
}

func (engine *Engine) say(task string, format string, args ...any) {
	if engine.Printer.JSON() {
		return
	}
	engine.Printer.Line("%s %s", engine.reporter.Prefix(task), fmt.Sprintf(format, args...))
}

// announceRestart reports a restart: a line for people, an event for programs.
func (engine *Engine) announceRestart(task, cause string, took time.Duration) {
	if engine.Printer.JSON() {
		_ = engine.Printer.Event("restarted", map[string]any{"task": task, "cause": cause, "durationMs": took.Milliseconds()})
		return
	}
	engine.say(task, "↻ restarted (%s) ← %s", took.Round(time.Millisecond), cause)
}

// releaseMemory hands the heap a cycle used (file lists, hashes, archives)
// back to the OS. A watch idles for hours between cycles, and Go otherwise
// keeps that memory resident.
func releaseMemory() { debug.FreeOSMemory() }
