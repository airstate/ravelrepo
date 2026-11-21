package watch

import (
	"iter"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/social-square/ravel/internal/state"
	"github.com/social-square/ravel/internal/watch/backend"
)

// Status is the live state of one watch, served on its control socket.
type Status struct {
	Schema      string         `json:"schema"`
	Environment string         `json:"environment"`
	PID         int            `json:"pid"`
	StartedAt   time.Time      `json:"startedAt"`
	Watches     int            `json:"watches"`
	EventsSeen  int            `json:"eventsSeen"`
	Dropped     int            `json:"eventsDropped"`
	Cycles      int            `json:"cycles"`     // started
	CyclesDone  int            `json:"cyclesDone"` // finished: every restart of the cycle is done
	Tasks       []ServerStatus `json:"tasks"`
}

// ServerStatus is one persistent task.
type ServerStatus struct {
	Task        string    `json:"task"`
	State       string    `json:"state"`
	PGID        int       `json:"pgid,omitempty"`
	StartedAt   time.Time `json:"startedAt,omitzero"`
	LastRestart *Event    `json:"lastRestart,omitempty"`
	LastError   *Event    `json:"lastError,omitempty"`
}

// publishStatus replaces the snapshot the control socket serves. Only the
// loop calls it, so a status request never waits for a running cycle.
func (engine *Engine) publishStatus() {
	status := Status{
		Schema: "ravel/watch@1", Environment: state.Environment(), PID: os.Getpid(),
		StartedAt: engine.startedAt, EventsSeen: engine.events, Dropped: engine.dropped, Cycles: engine.cycles, CyclesDone: engine.cyclesDone,
		Tasks: []ServerStatus{},
	}
	if counter, ok := engine.Backend.(backend.Count); ok {
		status.Watches = counter.Watches()
	}
	for _, id := range sortedKeys(engine.servers) {
		srv := engine.servers[id]
		entry := ServerStatus{Task: id, State: srv.state, LastRestart: srv.lastRestart, LastError: srv.lastError}
		if srv.process != nil {
			entry.PGID = srv.process.Pgid
			entry.StartedAt = srv.startedAt
		}
		status.Tasks = append(status.Tasks, entry)
	}
	engine.snapshot.Store(&status)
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
