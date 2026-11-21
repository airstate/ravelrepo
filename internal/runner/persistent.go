package runner

import (
	"context"
	"fmt"
	"time"

	"github.com/social-square/ravel/internal/graph"
)

// startPersistent starts a long-running task once its dependencies are
// done. It counts as done for scheduling as soon as it is running.
func (engine *Engine) startPersistent(_ context.Context, node *graph.Node) {
	engine.Reporter.TaskStarted(node.ID, "persistent")
	process, err := engine.spawn(node, &taskLog{})
	if err != nil {
		engine.record(Result{Task: node.ID, Outcome: OutcomeFailed, Cause: err.Error()})
		return
	}
	engine.resultsMutex.Lock()
	engine.results[node.ID] = Result{Task: node.ID, Outcome: OutcomeStarted}
	engine.resultsMutex.Unlock()
	_ = process
}

// superviseRunning waits for the persistent tasks rav run started. One that
// exits non-zero stops the others and the run fails; one that exits 0
// leaves the others running. Cancelling ctx (Ctrl-C) stops them all.
func (engine *Engine) superviseRunning(ctx context.Context) {
	type exit struct {
		id      string
		code    int
		elapsed time.Duration
	}
	engine.processesMutex.Lock()
	running := map[string]bool{}
	exits := make(chan exit, len(engine.processes))
	for id, process := range engine.processes {
		running[id] = true
		started := time.Now()
		go func() {
			<-process.Done()
			exits <- exit{id: id, code: process.ExitCode(), elapsed: time.Since(started)}
		}()
	}
	engine.processesMutex.Unlock()

	for len(running) > 0 {
		select {
		case <-ctx.Done():
			engine.stopAll()
			for id := range running {
				engine.record(Result{Task: id, Outcome: OutcomeCancelled, Cause: "stopped"})
			}
			return
		case ended := <-exits:
			delete(running, ended.id)
			engine.forget(ended.id)
			result := Result{Task: ended.id, Outcome: OutcomeExited, ExitCode: ended.code, DurationMs: ended.elapsed.Milliseconds()}
			if ended.code != 0 {
				result.Outcome = OutcomeFailed
				result.Cause = fmt.Sprintf("exited with code %d", ended.code)
				engine.record(result)
				engine.stopAll()
				for id := range running {
					engine.record(Result{Task: id, Outcome: OutcomeCancelled, Cause: "stopped because " + ended.id + " failed"})
				}
				return
			}
			engine.record(result)
		}
	}
}

// stopAll stops every running group in parallel, each with its own grace,
// and refuses new starts from then on.
func (engine *Engine) stopAll() {
	engine.processesMutex.Lock()
	engine.stopping = true
	processes := make(map[string]stopTarget, len(engine.processes))
	for id, process := range engine.processes {
		processes[id] = stopTarget{process: process, grace: time.Duration(engine.Graph.Nodes[id].Def.StopGrace()) * time.Millisecond}
	}
	engine.processesMutex.Unlock()
	done := make(chan struct{}, len(processes))
	for _, target := range processes {
		go func() {
			target.process.Stop(target.grace)
			done <- struct{}{}
		}()
	}
	for range processes {
		<-done
	}
}

type stopTarget struct {
	process interface{ Stop(time.Duration) }
	grace   time.Duration
}
