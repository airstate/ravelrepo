package watch

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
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

// HeartbeatInterval is how often watch.json proves the watch is alive; it is
// the only timer that fires while nothing changes.
const HeartbeatInterval = 10 * time.Second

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
	// Requests, when set, delivers rav restart requests (SIGUSR1 in
	// production; a channel in tests).
	Requests <-chan struct{}

	ws         *workspace.Workspace
	cfg        *config.Config
	graph      *graph.Graph
	tree       *tree
	reporter   *runner.PrinterReporter
	servers    map[string]*server
	hashes     map[string]string // last known hash per non-persistent task
	rerunnable map[string]bool   // non-persistent tasks some rerunDependencies server needs
	dirty      map[string]bool   // non-persistent tasks an event touched
	ownDirty   map[string]bool   // row-4 servers whose own inputs changed
	reload     bool
	exits      chan exited
	cycles     int
	events     int
	dropped    int
	startedAt  time.Time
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
	if err := refuseIfOtherEnvironmentWatches(engine.Root, engine.Clock); err != nil {
		return err
	}
	engine.init()
	if err := engine.load(); err != nil {
		return err
	}
	if err := engine.tree.watch(engine.graph); err != nil {
		return err
	}
	engine.initialCycle(ctx)
	defer func() {
		engine.stopAllServers()
		engine.writeStatus()
	}()
	return engine.loop(ctx)
}

func (engine *Engine) init() {
	if engine.Clock == nil {
		engine.Clock = clockwork.NewRealClock()
	}
	if engine.Debounce <= 0 {
		engine.Debounce = time.Duration(config.DefaultDebounceMs) * time.Millisecond
	}
	engine.tree = newTree(engine.Root, engine.Backend)
	engine.servers = map[string]*server{}
	engine.hashes = map[string]string{}
	engine.dirty = map[string]bool{}
	engine.ownDirty = map[string]bool{}
	engine.exits = make(chan exited, 64)
	engine.startedAt = engine.Clock.Now()
}

func (engine *Engine) loop(ctx context.Context) error {
	usr1 := make(chan os.Signal, 1)
	signal.Notify(usr1, syscall.SIGUSR1)
	defer signal.Stop(usr1)
	requests := engine.Requests
	if requests == nil {
		bridge := make(chan struct{}, 1)
		go func() {
			for range usr1 {
				bridge <- struct{}{}
			}
		}()
		requests = bridge
	}
	heartbeat := engine.Clock.NewTicker(HeartbeatInterval)
	defer heartbeat.Stop()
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
			if engine.mark(change) {
				if debounce == nil {
					debounce = engine.Clock.NewTimer(engine.Debounce)
				} else {
					debounce.Reset(engine.Debounce)
				}
			}
		case <-debounced():
			debounce = nil
			engine.cycle(ctx)
		case ended := <-engine.exits:
			engine.onExit(ended)
		case <-requests:
			engine.handleRequests()
		case <-heartbeat.Chan():
			engine.writeStatus()
		}
	}
}

// mark records what an event dirties. It reports whether a cycle is due.
func (engine *Engine) mark(change backend.Event) bool {
	engine.events++
	if change.Overflow {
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
