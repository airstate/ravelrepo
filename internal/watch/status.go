package watch

import (
	"iter"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/jonboulle/clockwork"

	"github.com/social-square/ravel/internal/diag"
	"github.com/social-square/ravel/internal/lock"
	"github.com/social-square/ravel/internal/state"
	"github.com/social-square/ravel/internal/watch/backend"
)

// Status is watch.json: the live state of one watch, for rav status.
type Status struct {
	Schema      string         `json:"schema"`
	Environment string         `json:"environment"`
	PID         int            `json:"pid"`
	StartedAt   time.Time      `json:"startedAt"`
	HeartbeatAt time.Time      `json:"heartbeatAt"`
	Watches     int            `json:"watches"`
	EventsSeen  int            `json:"eventsSeen"`
	Dropped     int            `json:"eventsDropped"`
	Cycles      int            `json:"cycles"`
	Tasks       []ServerStatus `json:"tasks"`
}

// ServerStatus is one persistent task in watch.json.
type ServerStatus struct {
	Task        string `json:"task"`
	State       string `json:"state"`
	PGID        int    `json:"pgid,omitempty"`
	UptimeMs    int64  `json:"uptimeMs,omitempty"`
	LastRestart *event `json:"lastRestart,omitempty"`
	LastError   *event `json:"lastError,omitempty"`
}

// FreshFor is how recent a heartbeat must be for a watch to count as alive.
const FreshFor = 3 * HeartbeatInterval

func (engine *Engine) writeStatus() {
	now := engine.Clock.Now()
	status := Status{
		Schema: "ravel/watch@1", Environment: state.Environment(), PID: os.Getpid(),
		StartedAt: engine.startedAt, HeartbeatAt: now, EventsSeen: engine.events, Dropped: engine.dropped, Cycles: engine.cycles,
	}
	if counter, ok := engine.Backend.(backend.Count); ok {
		status.Watches = counter.Watches()
	}
	for _, id := range sortedKeys(engine.servers) {
		srv := engine.servers[id]
		entry := ServerStatus{Task: id, State: srv.state, LastRestart: srv.lastRestart, LastError: srv.lastError}
		if srv.process != nil {
			entry.PGID = srv.process.Pgid
			entry.UptimeMs = now.Sub(srv.startedAt).Milliseconds()
		}
		status.Tasks = append(status.Tasks, entry)
	}
	_ = lock.WriteJSON(engine.Store.WatchStatePath(), status)
}

// ReadStatuses reads watch.json of every environment in the checkout.
func ReadStatuses(root string) []Status {
	statuses := []Status{}
	for _, dir := range state.EnvironmentDirs(root) {
		status := Status{}
		if lock.ReadJSON(filepath.Join(dir, "watch.json"), &status) == nil {
			statuses = append(statuses, status)
		}
	}
	return statuses
}

// Alive reports whether a status's heartbeat is fresh.
func (status Status) Alive(now time.Time) bool { return now.Sub(status.HeartbeatAt) < FreshFor }

// refuseIfOtherEnvironmentWatches stops a second watch in another
// environment of the same checkout (the macOS host and the container),
// which flock cannot see.
func refuseIfOtherEnvironmentWatches(root string, clock clockwork.Clock) error {
	if clock == nil {
		clock = clockwork.NewRealClock()
	}
	for _, status := range ReadStatuses(root) {
		if status.Environment != state.Environment() && status.Alive(clock.Now()) {
			return diag.New(diag.CodeWatchRunning, "a watch is running in %s for this checkout", status.Environment).
				WithSuggestion("stop it first, or use it: docker compose exec mono rav status")
		}
	}
	return nil
}

// RequestRestart asks the running watch to restart one persistent task: it
// writes a request file and signals the watch with SIGUSR1.
func RequestRestart(store *state.Store, task string, pid int) error {
	path := filepath.Join(store.RequestsDir(), lock.SafeName(task)+".json")
	if err := lock.WriteJSON(path, map[string]string{"schema": "ravel/restart-request@1", "task": task}); err != nil {
		return err
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return process.Signal(syscall.SIGUSR1)
}

func (engine *Engine) handleRequests() {
	entries, err := os.ReadDir(engine.Store.RequestsDir())
	if err != nil {
		return
	}
	for _, entry := range entries {
		path := filepath.Join(engine.Store.RequestsDir(), entry.Name())
		request := map[string]string{}
		_ = lock.ReadJSON(path, &request)
		_ = os.Remove(path)
		if srv, ok := engine.servers[request["task"]]; ok {
			engine.restartServer(srv, "rav restart")
		}
	}
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

func keys(m map[string]bool) iter.Seq[string] { return maps.Keys(m) }

func keysOf(m map[string]bool) iter.Seq[string] { return maps.Keys(m) }

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
