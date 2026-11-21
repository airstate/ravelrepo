package watch

import (
	"context"
	"encoding/json"

	"github.com/social-square/ravel/internal/graph"
)

// definition is what makes two versions of a task the same task.
func definition(node *graph.Node) string {
	encoded, _ := json.Marshal(struct {
		Script string
		Def    any
		Deps   []string
	}{node.Script, node.Def, node.Deps})
	return string(encoded)
}

// reloadConfig re-reads ravel.json, the workspace and the graph after a
// config file changed. An invalid config keeps the old one running. Tasks
// whose definition is unchanged keep running untouched, so a package.json
// version bump never kills next dev; removed or changed persistent tasks
// stop, and new or changed ones start once their dependencies are built.
func (engine *Engine) reloadConfig(ctx context.Context) {
	old := engine.graph
	oldWS, oldCfg, oldRerunnable, oldReporter := engine.ws, engine.cfg, engine.rerunnable, engine.reporter
	if err := engine.load(); err != nil {
		engine.ws, engine.cfg, engine.graph, engine.rerunnable, engine.reporter = oldWS, oldCfg, old, oldRerunnable, oldReporter
		engine.Printer.Notice("ravel: the new config is invalid, so the old one stays in use: %v", err)
		// A reload can come from an overflow, which needs the rescan anyway.
		if err := engine.tree.watch(engine.graph); err != nil {
			engine.Printer.Notice("ravel: rescanning the watched packages failed: %v", err)
		}
		return
	}
	added, removed, changed := []string{}, []string{}, []string{}
	for id, node := range engine.graph.Nodes {
		before, existed := old.Nodes[id]
		switch {
		case !existed:
			added = append(added, id)
		case definition(before) != definition(node):
			changed = append(changed, id)
		}
	}
	for id := range old.Nodes {
		if _, still := engine.graph.Nodes[id]; !still {
			removed = append(removed, id)
		}
	}
	for _, id := range append(append([]string{}, removed...), changed...) {
		if srv, ok := engine.servers[id]; ok {
			engine.stopServer(srv)
			delete(engine.servers, id)
		}
	}
	starting := map[string]bool{}
	for _, id := range append(append([]string{}, added...), changed...) {
		node := engine.graph.Nodes[id]
		if node.Def.Persistent {
			starting[id] = true
			continue
		}
		engine.dirty[id] = true
	}
	if err := engine.tree.watch(engine.graph); err != nil {
		engine.Printer.Notice("ravel: watching the new packages failed: %v", err)
	}
	switch {
	case len(added)+len(removed)+len(changed) == 0:
		// Nothing changed (a version bump, or a reload after an overflow).
	case engine.Printer.JSON():
		_ = engine.Printer.Event("config_reloaded", map[string]any{"added": added, "removed": removed, "changed": changed})
	default:
		engine.Printer.Notice("ravel: config reloaded (%d added, %d removed, %d changed)", len(added), len(removed), len(changed))
	}
	if len(starting) == 0 {
		return
	}
	deps := map[string]bool{}
	for id := range starting {
		for dep := range engine.graph.Closure(engine.graph.Nodes[id].Deps) {
			if !engine.graph.Nodes[dep].Def.Persistent {
				deps[dep] = true
			}
		}
	}
	results := engine.runSubgraph(ctx, deps, nil)
	engine.remember(results)
	for id := range starting {
		if engine.graph.Nodes[id].NoOp() {
			continue // its dependencies ran above; there is nothing to start
		}
		srv := &server{node: engine.graph.Nodes[id], state: "waiting"}
		engine.servers[id] = srv
		if blocked := failedDep(engine.graph, id, results); blocked != "" {
			srv.state = "failed-deps"
			continue
		}
		engine.startServer(srv)
	}
}
