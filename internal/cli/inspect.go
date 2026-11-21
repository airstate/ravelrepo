package cli

import (
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/social-square/ravel/internal/diag"
	"github.com/social-square/ravel/internal/filter"
	"github.com/social-square/ravel/internal/graph"
	"github.com/social-square/ravel/internal/state"
	"github.com/social-square/ravel/internal/workspace"
)

func newWhy(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "why <pkg#task>",
		Short: "Explain the last decision about a task: why it ran, skipped or restored",
		Example: "  rav why @social-square/core#build\n" +
			"  rav why @social-square/persistence#build:no-check --json",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workspace.FindRoot(app.Dir)
			if err != nil {
				return err
			}
			store := state.Open(root)
			why, ok := store.ReadWhy(args[0])
			if !ok {
				pkg, task, _ := strings.Cut(args[0], "#")
				return diag.New(diag.CodeTaskNotFound, "ravel has no record of %s in this checkout", args[0]).
					WithSuggestion("run it first: rav run %s --filter=%s", firstNonEmpty(task, "<task>"), pkg)
			}
			log := store.LogPath(why.Task)
			if app.Printer.JSON() {
				return app.Printer.Document("why", map[string]any{
					"task": why.Task, "decision": why.Decision, "cause": why.Cause, "restoredFrom": why.RestoredFrom,
					"hash": why.Hash, "at": time.Unix(0, why.AtNs).UTC(), "log": log,
				})
			}
			line := why.Task + ": " + why.Decision
			if why.Cause != "" {
				line += " ← " + why.Cause
			}
			if why.RestoredFrom != "" {
				line += " (built in " + why.RestoredFrom + ")"
			}
			app.Printer.Line("%s", line)
			app.Printer.Line("%s", app.Printer.Paint(styleMuted, "  "+time.Since(time.Unix(0, why.AtNs)).Round(time.Second).String()+" ago · log "+displayPath(log)))
			return nil
		},
	}
}

func newGraph(app *App) *cobra.Command {
	filters := []string{}
	command := &cobra.Command{
		Use:   "graph <task>...",
		Short: "Print the task graph: each task with the tasks it waits for",
		Example: "  rav graph dev --filter=@social-square/core...\n" +
			"  rav graph build --filter=@social-square/app --json",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, tasks []string) error {
			ws, cfg, err := app.Workspace()
			if err != nil {
				return err
			}
			names, err := filter.Select(ws, filters)
			if err != nil {
				return err
			}
			built, err := graph.Build(ws, cfg, tasks, names, false)
			if err != nil {
				return err
			}
			if app.Printer.JSON() {
				return app.Printer.Document("graph", graphDocument(built))
			}
			seen := map[string]bool{}
			for _, root := range built.Roots {
				app.printTree(built, root, "", seen)
			}
			return nil
		},
	}
	command.Flags().StringArrayVarP(&filters, "filter", "F", nil, "select packages: pkg, pkg..., ...pkg, ./path/glob, !pkg (repeatable)")
	return command
}

type graphNode struct {
	Task       string `json:"task"`
	Package    string `json:"package"`
	Command    string `json:"command"`
	Persistent bool   `json:"persistent,omitempty"`
}

type graphEdge struct {
	From string `json:"from"` // waits for To
	To   string `json:"to"`
}

func graphDocument(built *graph.Graph) map[string]any {
	nodes, edges := []graphNode{}, []graphEdge{}
	for _, id := range built.Order {
		node := built.Nodes[id]
		nodes = append(nodes, graphNode{Task: id, Package: node.Package.Name, Command: node.Script, Persistent: node.Def.Persistent})
		for _, dep := range node.Deps {
			edges = append(edges, graphEdge{From: id, To: dep})
		}
	}
	return map[string]any{"roots": append([]string{}, built.Roots...), "nodes": nodes, "edges": edges}
}

// printTree prints a node and, indented, what it waits for. A node printed
// before shows once more without its subtree.
func (app *App) printTree(built *graph.Graph, id, indent string, seen map[string]bool) {
	node := built.Nodes[id]
	label := id
	switch {
	case node.NoOp():
		label += app.Printer.Paint(styleMuted, " (no script)")
	case node.Def.Persistent:
		label += app.Printer.Paint(styleMuted, " (persistent)")
	}
	if seen[id] && len(node.Deps) > 0 {
		app.Printer.Line("%s%s%s", indent, label, app.Printer.Paint(styleMuted, " (see above)"))
		return
	}
	seen[id] = true
	app.Printer.Line("%s%s", indent, label)
	for _, dep := range node.Deps {
		app.printTree(built, dep, indent+"  ", seen)
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
