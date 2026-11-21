package watch

import (
	"context"
	"slices"

	"github.com/social-square/ravel/internal/config"
	"github.com/social-square/ravel/internal/filter"
	"github.com/social-square/ravel/internal/graph"
	"github.com/social-square/ravel/internal/runner"
	"github.com/social-square/ravel/internal/workspace"
)

// load reads the workspace, config and task graph.
func (engine *Engine) load() error {
	ws, err := workspace.Load(engine.Root)
	if err != nil {
		return err
	}
	cfg, err := config.Load(engine.Root + "/" + config.FileName)
	if err != nil {
		return err
	}
	names, err := filter.Select(ws, engine.Filters)
	if err != nil {
		return err
	}
	built, err := graph.Build(ws, cfg, engine.Tasks, names, true)
	if err != nil {
		return err
	}
	engine.ws, engine.cfg, engine.graph = ws, cfg, built
	engine.rerunnable = rerunnable(built)
	if engine.reporter == nil {
		// One for the watch's life: server output goroutines hold it, and a
		// reload must not swap it under them.
		engine.reporter = &runner.PrinterReporter{Printer: engine.Printer}
	}
	return nil
}

// rerunnable is every non-persistent task in the transitive dependencies of
// a persistent task with rerunDependencies: true.
func rerunnable(built *graph.Graph) map[string]bool {
	needed := []string{}
	for _, node := range built.Nodes {
		if node.Def.Persistent && node.Def.RerunDependenciesOrDefault() {
			needed = append(needed, node.Deps...)
		}
	}
	result := map[string]bool{}
	for id := range built.Closure(needed) {
		if !built.Nodes[id].Def.Persistent {
			result[id] = true
		}
	}
	return result
}

// initialCycle builds every dependency of every persistent task once, then
// starts the persistent tasks whose dependencies succeeded.
func (engine *Engine) initialCycle(ctx context.Context) {
	all := map[string]bool{}
	for id, node := range engine.graph.Nodes {
		if !node.Def.Persistent {
			all[id] = true
		}
	}
	results := engine.runSubgraph(ctx, all, nil)
	engine.remember(results)
	for _, id := range engine.graph.Order {
		node := engine.graph.Nodes[id]
		if !node.Def.Persistent || node.NoOp() {
			continue
		}
		srv := &server{node: node, state: "waiting"}
		engine.servers[id] = srv
		if blocked := failedDep(engine.graph, id, results); blocked != "" {
			srv.state = "failed-deps"
			engine.say(id, "✗ not started: %s failed", blocked)
			continue
		}
		engine.startServer(srv)
	}
	engine.publishStatus()
}

// cycle reruns what changed and restarts what the configuration says to.
func (engine *Engine) cycle(ctx context.Context) {
	engine.cycles++
	if engine.reload {
		engine.reload = false
		engine.reloadConfig(ctx)
	}
	affected := map[string]bool{}
	for id := range engine.dirty {
		affected[id] = true
	}
	for id := range engine.graph.Dependents(engine.dirty) {
		if engine.rerunnable[id] {
			affected[id] = true
		}
	}
	stoppedFirst := map[string]bool{}
	for id, srv := range engine.servers {
		if srv.node.Def.Restart == config.RestartStopFirst && srv.node.Def.RerunDependenciesOrDefault() && dependsOnAny(engine.graph, id, affected) {
			engine.stopServer(srv)
			stoppedFirst[id] = true
		}
	}
	results := engine.runSubgraph(ctx, affected, engine.dirty)
	engine.dirty = map[string]bool{}
	engine.changedPaths = map[string]map[string]bool{}
	changed := map[string]string{} // task -> cause
	for id, result := range results {
		if result.Hash != "" && result.Hash != engine.hashes[id] && !result.Failed() {
			changed[id] = result.Cause
		}
	}
	engine.remember(results)
	for _, id := range sortedKeys(engine.servers) {
		engine.afterCycle(engine.servers[id], results, changed, stoppedFirst[id])
	}
	engine.ownDirty = map[string]bool{}
	engine.cyclesDone++
	engine.publishStatus()
}

func (engine *Engine) afterCycle(srv *server, results map[string]runner.Result, changed map[string]string, stoppedFirst bool) {
	id, def := srv.node.ID, srv.node.Def
	if blocked := failedDep(engine.graph, id, results); blocked != "" {
		engine.say(id, "✗ %s failed; %s", blocked, map[bool]string{true: "stays stopped until it succeeds", false: "the old process keeps running"}[stoppedFirst || def.Restart == config.RestartStopFirst])
		return
	}
	cause := ""
	if def.RerunDependenciesOrDefault() {
		for _, dep := range slices.Sorted(keys(engine.graph.Closure(srv.node.Deps))) {
			if reason, ok := changed[dep]; ok && cause == "" {
				cause = dep + ": " + reason
			}
		}
	} else if engine.ownDirty[id] {
		cause = "its own input changed"
	}
	switch {
	case stoppedFirst:
		engine.startServer(srv)
		engine.announceRestart(id, firstNonEmpty(cause, "a dependency re-ran"), 0)
	case cause != "" && restartable(def):
		engine.restartServer(srv, cause)
	}
}

// runSubgraph runs the given non-persistent tasks and every dependency they
// need (which usually stat-skip), and returns the results by task.
func (engine *Engine) runSubgraph(ctx context.Context, tasks map[string]bool, dirty map[string]bool) map[string]runner.Result {
	results := map[string]runner.Result{}
	if len(tasks) == 0 {
		return results
	}
	keep := engine.graph.Closure(slices.Collect(keysOf(tasks)))
	sub := engine.graph.Subgraph(keep)
	run := &runner.Engine{
		Root: engine.Root, WS: engine.ws, Config: engine.cfg, Graph: sub, Store: engine.Store, Cache: engine.Cache,
		Reporter: engine.reporter, Environ: engine.Environ, Options: engine.Options, WatchDirty: dirty,
		WatchChanged: engine.changedPaths,
	}
	list, err := run.Run(ctx)
	if err != nil {
		engine.Printer.Notice("ravel: %v", err)
	}
	for _, result := range list {
		results[result.Task] = result
	}
	return results
}

// remember records the hash of every successful result, the baseline a
// later cycle compares with to decide what changed.
func (engine *Engine) remember(results map[string]runner.Result) {
	for id, result := range results {
		if result.Hash != "" && !result.Failed() {
			engine.hashes[id] = result.Hash
		}
	}
}

func failedDep(built *graph.Graph, id string, results map[string]runner.Result) string {
	for _, dep := range slices.Sorted(keys(built.Closure(built.Nodes[id].Deps))) {
		if result, ok := results[dep]; ok && result.Failed() {
			return dep
		}
	}
	return ""
}

func dependsOnAny(built *graph.Graph, id string, set map[string]bool) bool {
	for dep := range built.Closure(built.Nodes[id].Deps) {
		if set[dep] {
			return true
		}
	}
	return false
}
