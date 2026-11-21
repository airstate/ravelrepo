// Package graph expands requested tasks into the task graph: one node per
// package#task, with edges from each dependency to the task that needs it.
package graph

import (
	"errors"
	"maps"
	"slices"
	"strings"

	dag "github.com/dominikbraun/graph"

	"github.com/social-square/ravel/internal/config"
	"github.com/social-square/ravel/internal/diag"
	"github.com/social-square/ravel/internal/workspace"
)

// Node is one task in one package.
type Node struct {
	ID      string // "@scope/pkg#task"
	Package *workspace.Package
	Task    string
	Def     config.Task
	DefKey  string // the ravel.json key that defined it: "task" or "pkg#task"
	Script  string // package.json script text; "" for a no-op node
	Deps    []string
}

// NoOp reports whether the package has no script for the task. A no-op node
// runs nothing, but it stays in the graph so dependencies flow through it.
func (node *Node) NoOp() bool { return node.Script == "" }

// Graph is the expanded task graph.
type Graph struct {
	Nodes map[string]*Node
	Roots []string // the requested nodes, sorted
	Order []string // every node, dependencies first, stable
	dag   dag.Graph[string, string]
}

// ID formats a node ID.
func ID(packageName, task string) string { return packageName + "#" + task }

// Build expands tasks for packages. Requested tasks whose package lacks the
// script are left out, unless keepMissingRoots is set; dependencies are
// always kept, as no-op nodes when needed.
func Build(ws *workspace.Workspace, cfg *config.Config, tasks []string, packages []string, keepMissingRoots bool) (*Graph, error) {
	builder := &builder{ws: ws, cfg: cfg, graph: &Graph{
		Nodes: map[string]*Node{},
		dag:   dag.New(dag.StringHash, dag.Directed(), dag.PreventCycles()),
	}}
	for _, task := range tasks {
		if !builder.taskKnown(task) {
			return nil, diag.New(diag.CodeTaskNotFound, "no task %q in %s", task, config.FileName).
				WithSuggestion("%s", diag.DidYouMean(task, builder.knownTaskNames()))
		}
	}
	if err := builder.checkScopedKeys(); err != nil {
		return nil, err
	}
	for _, packageName := range packages {
		pkg, _ := ws.Package(packageName)
		for _, task := range tasks {
			if pkg.Scripts[task] == "" && !keepMissingRoots {
				continue
			}
			if _, _, defined := builder.definition(pkg.Name, task); !defined {
				continue // only other packages define it (a pkg#task key)
			}
			id, err := builder.add(pkg, task)
			if err != nil {
				return nil, err
			}
			builder.graph.Roots = append(builder.graph.Roots, id)
		}
	}
	slices.Sort(builder.graph.Roots)
	order, err := dag.StableTopologicalSort(builder.graph.dag, func(a, b string) bool { return a < b })
	if err != nil {
		return nil, diag.New(diag.CodeInternal, "order the task graph: %v", err).Wrap(err)
	}
	builder.graph.Order = order
	if err := builder.checkPersistentEdges(); err != nil {
		return nil, err
	}
	return builder.graph, builder.checkOutputRoots()
}

type builder struct {
	ws    *workspace.Workspace
	cfg   *config.Config
	graph *Graph
}

// add inserts pkg#task and, recursively, its dependencies. It returns the ID.
func (b *builder) add(pkg *workspace.Package, task string) (string, error) {
	id := ID(pkg.Name, task)
	if _, exists := b.graph.Nodes[id]; exists {
		return id, nil
	}
	definition, key, found := b.definition(pkg.Name, task)
	if !found {
		return "", diag.New(diag.CodeTaskNotFound, "%s needs task %q, which %s does not define", pkg.Name, task, config.FileName)
	}
	node := &Node{ID: id, Package: pkg, Task: task, Def: definition, DefKey: key, Script: pkg.Scripts[task]}
	b.graph.Nodes[id] = node
	if err := b.graph.dag.AddVertex(id); err != nil {
		return "", diag.New(diag.CodeInternal, "add %s: %v", id, err).Wrap(err)
	}
	dependencies, err := b.dependencyTargets(pkg, task, definition)
	if err != nil {
		return "", err
	}
	for _, target := range dependencies {
		depID, err := b.add(target.pkg, target.task)
		if err != nil {
			return "", err
		}
		if err := b.graph.dag.AddEdge(depID, id); err != nil {
			return "", b.edgeError(depID, id, err)
		}
		node.Deps = append(node.Deps, depID)
	}
	slices.Sort(node.Deps)
	node.Deps = slices.Compact(node.Deps)
	return id, nil
}

type target struct {
	pkg  *workspace.Package
	task string
}

func (b *builder) dependencyTargets(pkg *workspace.Package, task string, definition config.Task) ([]target, error) {
	targets := []target{}
	for _, entry := range definition.DependsOn {
		switch {
		case strings.HasPrefix(entry, "^"):
			for _, depName := range pkg.Deps {
				dep, _ := b.ws.Package(depName)
				targets = append(targets, target{dep, strings.TrimPrefix(entry, "^")})
			}
		case strings.Contains(entry, "#"):
			packageName, depTask, _ := strings.Cut(entry, "#")
			dep, ok := b.ws.Package(packageName)
			if !ok {
				return nil, diag.New(diag.CodeConfigInvalid, "%s#%s depends on %s, but there is no package %q", pkg.Name, task, entry, packageName).
					WithSuggestion("%s", diag.DidYouMean(packageName, b.ws.Names())).At(b.cfg.Path, 0)
			}
			targets = append(targets, target{dep, depTask})
		default:
			targets = append(targets, target{pkg, entry})
		}
	}
	return targets, nil
}

// definition finds pkg#task, else the generic task.
func (b *builder) definition(packageName, task string) (config.Task, string, bool) {
	if definition, ok := b.cfg.Tasks[ID(packageName, task)]; ok {
		return definition, ID(packageName, task), true
	}
	definition, ok := b.cfg.Tasks[task]
	return definition, task, ok
}

func (b *builder) taskKnown(task string) bool {
	return slices.Contains(b.knownTaskNames(), task)
}

func (b *builder) knownTaskNames() []string {
	names := []string{}
	for key := range b.cfg.Tasks {
		_, task, scoped := strings.Cut(key, "#")
		if !scoped {
			task = key
		}
		names = append(names, task)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func (b *builder) edgeError(from, to string, err error) error {
	if !errors.Is(err, dag.ErrEdgeCreatesCycle) {
		return diag.New(diag.CodeInternal, "link %s to %s: %v", from, to, err).Wrap(err)
	}
	path, _ := dag.ShortestPath(b.graph.dag, to, from)
	cycle := append(path, to)
	return diag.New(diag.CodeTaskCycle, "dependency cycle: %s", strings.Join(cycle, " → ")).At(b.cfg.Path, 0)
}

// checkPersistentEdges rejects a non-persistent task that waits for a
// persistent one, which never finishes.
// checkOutputRoots refuses two tasks of one package whose output roots nest
// (dist and dist/types): each would own files the other writes, and neither
// owner record would notice. Equal roots are fine: they share one record.
func (b *builder) checkOutputRoots() error {
	type claim struct{ task, root string }
	byPackage := map[string][]claim{}
	for _, id := range b.graph.Order {
		node := b.graph.Nodes[id]
		for _, glob := range node.Def.Outputs {
			if strings.HasPrefix(glob, "!") {
				continue
			}
			root, err := config.OutputRoot(glob)
			if err != nil {
				continue // validation reports it
			}
			for _, other := range byPackage[node.Package.Dir] {
				if other.task != id && other.root != root && (strings.HasPrefix(root, other.root+"/") || strings.HasPrefix(other.root, root+"/")) {
					return diag.New(diag.CodeConfigInvalid, "%s writes %s and %s writes %s, which nest", other.task, other.root, id, root).
						At(b.cfg.Path, 0).WithSuggestion("give both the same output root, or roots that do not contain each other")
				}
			}
			byPackage[node.Package.Dir] = append(byPackage[node.Package.Dir], claim{task: id, root: root})
		}
	}
	return nil
}

// checkScopedKeys refuses a pkg#task key whose package does not exist: a
// typo would silently leave the generic definition in force.
func (b *builder) checkScopedKeys() error {
	for _, key := range slices.Sorted(maps.Keys(b.cfg.Tasks)) {
		packageName, _, scoped := strings.Cut(key, "#")
		if !scoped {
			continue
		}
		if _, ok := b.ws.Package(packageName); !ok {
			return diag.New(diag.CodeConfigInvalid, "tasks.%s names no workspace package %q", key, packageName).
				At(b.cfg.Path, b.cfg.Line("tasks."+key)).WithSuggestion("%s", diag.DidYouMean(packageName, b.ws.Names()))
		}
	}
	return nil
}

func (b *builder) checkPersistentEdges() error {
	for _, id := range b.graph.Order {
		node := b.graph.Nodes[id]
		for _, depID := range node.Deps {
			if dep := b.graph.Nodes[depID]; dep.Def.Persistent && !node.Def.Persistent {
				return diag.New(diag.CodeConfigInvalid, "%s depends on the persistent task %s, which never finishes", id, depID).At(b.cfg.Path, 0)
			}
		}
	}
	return nil
}
