package runner

import (
	"context"
	"sync"

	"github.com/social-square/ravel/internal/graph"
)

// schedule runs every node once its dependencies are done. Non-persistent
// tasks share Concurrency slots; persistent tasks take none. A failure stops
// new work unless Continue is set; dependents of a failed task are blocked.
func (engine *Engine) schedule(ctx context.Context, cancel context.CancelFunc) {
	remaining := map[string]int{}
	dependents := map[string][]string{}
	for _, id := range engine.Graph.Order {
		node := engine.Graph.Nodes[id]
		remaining[id] = len(node.Deps)
		for _, depID := range node.Deps {
			dependents[depID] = append(dependents[depID], id)
		}
	}
	slots := make(chan struct{}, engine.Options.Concurrency)
	finished := make(chan string)
	var running sync.WaitGroup
	launched := 0
	launch := func(id string) {
		launched++
		running.Go(func() {
			engine.runNode(ctx, engine.Graph.Nodes[id], slots)
			finished <- id
		})
	}
	for _, id := range engine.Graph.Order {
		if remaining[id] == 0 {
			launch(id)
		}
	}
	for done := 0; done < launched; done++ {
		id := <-finished
		failed := engine.result(id).Failed()
		if failed && !engine.Options.Continue {
			cancel()
		}
		for _, dependent := range dependents[id] {
			remaining[dependent]--
			if remaining[dependent] == 0 {
				launch(dependent)
			}
		}
	}
	running.Wait()
}

// runNode decides and runs one node. It never returns before the node has
// a recorded result.
func (engine *Engine) runNode(ctx context.Context, node *graph.Node, slots chan struct{}) {
	if blocker := engine.failedDependency(node); blocker != "" {
		engine.record(Result{Task: node.ID, Outcome: OutcomeBlocked, Cause: "dependency " + blocker + " did not succeed"})
		return
	}
	if ctx.Err() != nil {
		engine.record(Result{Task: node.ID, Outcome: OutcomeCancelled, Cause: "the run was stopped"})
		return
	}
	if node.Def.Persistent && !node.NoOp() {
		engine.startPersistent(ctx, node)
		return
	}
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		engine.record(Result{Task: node.ID, Outcome: OutcomeCancelled, Cause: "the run was stopped"})
		return
	}
	defer func() { <-slots }()
	engine.record(engine.runTask(ctx, node))
}

func (engine *Engine) failedDependency(node *graph.Node) string {
	for _, depID := range node.Deps {
		if engine.result(depID).Failed() {
			return depID
		}
	}
	return ""
}
