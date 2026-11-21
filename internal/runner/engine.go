// Package runner executes a task graph: it decides per task whether to
// skip, restore from the shared cache or run, runs tasks in dependency
// order under a concurrency limit, and supervises persistent tasks.
package runner

import (
	"context"
	"sync"

	"github.com/social-square/ravel/internal/cache"
	"github.com/social-square/ravel/internal/config"
	"github.com/social-square/ravel/internal/graph"
	"github.com/social-square/ravel/internal/hashing"
	"github.com/social-square/ravel/internal/state"
	"github.com/social-square/ravel/internal/supervisor"
	"github.com/social-square/ravel/internal/workspace"
)

// Options are the run flags.
type Options struct {
	Concurrency int
	Force       bool
	NoCache     bool
	Continue    bool
	Label       string // the checkout label recorded in cache entries
	ForceColor  bool   // set FORCE_COLOR for children (ravel's stdout is a TTY)
}

// Outcome is how a task ended.
type Outcome string

const (
	OutcomeRan       Outcome = "ran"
	OutcomeRestored  Outcome = "restored"
	OutcomeStatSkip  Outcome = "stat-skip"
	OutcomeHashSkip  Outcome = "hash-skip"
	OutcomeNoOp      Outcome = "no-op"
	OutcomeFailed    Outcome = "failed"
	OutcomeBlocked   Outcome = "blocked"
	OutcomeCancelled Outcome = "cancelled"
	OutcomeStarted   Outcome = "started" // a persistent task that is running
	OutcomeExited    Outcome = "exited"  // a persistent task that ended
)

// Result is one task's outcome.
type Result struct {
	Task       string  `json:"task"`
	Outcome    Outcome `json:"result"`
	Cause      string  `json:"cause,omitempty"`
	Hash       string  `json:"hash,omitempty"`
	DurationMs int64   `json:"durationMs"`
	ExitCode   int     `json:"exitCode,omitempty"`
	Log        string  `json:"log,omitempty"`
	// Internal is set when ravel itself failed (a walk, a hash, a restore),
	// not the task's script.
	Internal bool `json:"internal,omitempty"`
}

// Failed reports whether the outcome is a failure.
func (result Result) Failed() bool {
	return result.Outcome == OutcomeFailed || result.Outcome == OutcomeBlocked || result.Outcome == OutcomeCancelled
}

// Reporter receives progress. Implementations must be safe for concurrent use.
type Reporter interface {
	TaskStarted(task string, decision string)
	TaskLine(task string, stream supervisor.Stream, line string)
	TaskFinished(result Result)
}

// Engine runs one graph.
type Engine struct {
	Root     string
	WS       *workspace.Workspace
	Config   *config.Config
	Graph    *graph.Graph
	Store    *state.Store
	Cache    *cache.Cache // nil when there is no shared cache
	Reporter Reporter
	Environ  []string
	Options  Options
	// WatchDirty marks tasks a watch event touched; they skip the stat path.
	WatchDirty map[string]bool
	// WatchChanged lists, per package directory, the paths a watch event
	// named. Their memo entries are dropped: on a Docker Desktop mount a file
	// can briefly show its old attributes after the event.
	WatchChanged map[string]map[string]bool

	startedAtNs  int64
	scansMutex   sync.Mutex
	scans        map[string]*packageScan
	digestOnce   sync.Once
	digest       string
	digestErr    error
	fingerprints *hashing.Fingerprints

	resultsMutex sync.Mutex
	results      map[string]Result
	hashes       map[string]string

	processesMutex sync.Mutex
	processes      map[string]*supervisor.Process
	stopping       bool
}

// Run executes the graph and returns every task's result in graph order.
// It returns when every non-persistent task is done and every persistent
// task has exited, or ctx is cancelled.
func (engine *Engine) Run(ctx context.Context) ([]Result, error) {
	engine.init()
	engine.Store.RemoveStaleMarkers()
	startedAtNs, err := engine.Store.Now()
	if err != nil {
		return nil, err
	}
	engine.startedAtNs = startedAtNs
	defer engine.saveMemos()

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	engine.schedule(runCtx, cancelRun)
	engine.superviseRunning(ctx)

	results := make([]Result, 0, len(engine.Graph.Order))
	for _, id := range engine.Graph.Order {
		results = append(results, engine.result(id))
	}
	return results, nil
}

func (engine *Engine) init() {
	engine.scans = map[string]*packageScan{}
	engine.results = map[string]Result{}
	engine.hashes = map[string]string{}
	engine.processes = map[string]*supervisor.Process{}
	engine.fingerprints = &hashing.Fingerprints{Dir: engine.Root}
	if engine.Options.Concurrency < 1 {
		engine.Options.Concurrency = DefaultConcurrency
	}
}

// DefaultConcurrency matches turbo's default; core's vitest settings are
// tuned against it.
const DefaultConcurrency = 10

func (engine *Engine) record(result Result) {
	engine.resultsMutex.Lock()
	engine.results[result.Task] = result
	if result.Hash != "" {
		engine.hashes[result.Task] = result.Hash
	}
	engine.resultsMutex.Unlock()
	engine.Reporter.TaskFinished(result)
}

func (engine *Engine) result(id string) Result {
	engine.resultsMutex.Lock()
	defer engine.resultsMutex.Unlock()
	result, ok := engine.results[id]
	if !ok {
		return Result{Task: id, Outcome: OutcomeCancelled, Cause: "not started"}
	}
	return result
}

// depHashes returns the current hashes of a node's dependencies. A
// dependency that never ran in this invocation contributes its stamp's hash.
func (engine *Engine) depHashes(node *graph.Node) map[string]string {
	engine.resultsMutex.Lock()
	defer engine.resultsMutex.Unlock()
	hashes := map[string]string{}
	for _, depID := range node.Deps {
		hashes[depID] = engine.hashes[depID]
	}
	return hashes
}
