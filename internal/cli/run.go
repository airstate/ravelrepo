package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/social-square/ravel/internal/cache"
	"github.com/social-square/ravel/internal/diag"
	"github.com/social-square/ravel/internal/filter"
	"github.com/social-square/ravel/internal/graph"
	"github.com/social-square/ravel/internal/runner"
	"github.com/social-square/ravel/internal/state"
)

type runFlags struct {
	filters     []string
	concurrency int
	force       bool
	noCache     bool
	keepGoing   bool
	dry         bool
}

func newRun(app *App) *cobra.Command {
	flags := runFlags{}
	command := &cobra.Command{
		Use:   "run <task>...",
		Short: "Run tasks in dependency order, skipping what is up to date",
		Example: "  rav run build --filter=@social-square/core...\n" +
			"  rav run test --filter=!@social-square/db-tests\n" +
			"  rav run typecheck --dry --json",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, tasks []string) error {
			return app.run(cmd.Context(), tasks, flags)
		},
	}
	command.Flags().StringArrayVarP(&flags.filters, "filter", "F", nil, "select packages: pkg, pkg..., ...pkg, ./path/glob, !pkg (repeatable)")
	command.Flags().IntVar(&flags.concurrency, "concurrency", runner.DefaultConcurrency, "tasks to run at once (persistent tasks take no slot)")
	command.Flags().BoolVar(&flags.force, "force", false, "run every task; ignore stamps and the cache (results are still recorded)")
	command.Flags().BoolVar(&flags.noCache, "no-cache", false, "neither read nor write the shared cache")
	command.Flags().BoolVar(&flags.keepGoing, "continue", false, "keep running independent tasks after a failure")
	command.Flags().BoolVar(&flags.dry, "dry", false, "print the task plan without running it")
	return command
}

// Plan is the graph a run would execute.
type Plan struct {
	Tasks []PlanTask `json:"tasks"`
}

// PlanTask is one node of the plan.
type PlanTask struct {
	Task         string   `json:"task"`
	Package      string   `json:"package"`
	Dir          string   `json:"dir"`
	Command      string   `json:"command"`
	Dependencies []string `json:"dependencies"`
	Persistent   bool     `json:"persistent,omitempty"`
}

func (app *App) run(ctx context.Context, tasks []string, flags runFlags) error {
	ws, cfg, err := app.Workspace()
	if err != nil {
		return err
	}
	names, err := filter.Select(ws, flags.filters)
	if err != nil {
		return err
	}
	built, err := graph.Build(ws, cfg, tasks, names, true)
	if err != nil {
		return err
	}
	if flags.dry {
		return app.printPlan(built)
	}
	store := state.Open(ws.Root)
	app.warnAboutOrphans(store)
	label, cacheDir := checkoutLabel(ws.Root), cacheDirFor(ws.Root, cfg.Cache.Dir)
	app.Printer.Notice("%s", app.Printer.Paint(styleMuted, fmt.Sprintf("ravel · checkout %s · cache %s", label, displayPath(cacheDir))))

	signalCtx, received, stop := withSignals(ctx)
	defer stop()
	engine := &runner.Engine{
		Root: ws.Root, WS: ws, Config: cfg, Graph: built, Store: store,
		Cache:    &cache.Cache{Dir: cacheDir},
		Reporter: &runner.PrinterReporter{Printer: app.Printer},
		Environ:  os.Environ(),
		Options: runner.Options{
			Concurrency: flags.concurrency, Force: flags.force, NoCache: flags.noCache,
			Continue: flags.keepGoing, Label: label, ForceColor: app.Printer.Color,
		},
	}
	results, err := engine.Run(signalCtx)
	if err != nil {
		return err
	}
	if !flags.noCache {
		_, _ = engine.Cache.Prune(int64(maxSizeMB(cfg)) << 20) // the cache's size limit
	}
	app.summarise(results)
	if signal := received(); signal != nil {
		return interrupted(signal)
	}
	// Name a task that failed itself, not one cancelled or blocked by it.
	var first *runner.Result
	for index := range results {
		result := &results[index]
		if result.Failed() && (first == nil || first.Outcome != runner.OutcomeFailed && result.Outcome == runner.OutcomeFailed) {
			first = result
		}
	}
	if first == nil {
		return nil
	}
	if first.Internal {
		return diag.New(diag.CodeInternal, "%s: %s", first.Task, first.Cause)
	}
	failure := diag.New(diag.CodeTaskFailed, "%s %s", first.Task, first.Outcome)
	if first.Log != "" {
		failure = failure.WithSuggestion("the log is at %s", displayPath(first.Log))
	}
	return failure
}

func (app *App) printPlan(built *graph.Graph) error {
	plan := Plan{Tasks: []PlanTask{}}
	for _, id := range built.Order {
		node := built.Nodes[id]
		plan.Tasks = append(plan.Tasks, PlanTask{Task: id, Package: node.Package.Name, Dir: node.Package.Dir,
			Command: node.Script, Dependencies: append([]string{}, node.Deps...), Persistent: node.Def.Persistent})
	}
	if app.Printer.JSON() {
		return app.Printer.Document("plan", plan)
	}
	rows := app.newTable("TASK", "COMMAND", "AFTER")
	for _, task := range plan.Tasks {
		command := task.Command
		if command == "" {
			command = "(no script)"
		}
		rows.Row(task.Task, command, strings.Join(task.Dependencies, ", "))
	}
	app.Printer.Line("%s", rows.Render())
	return nil
}

func (app *App) summarise(results []runner.Result) {
	counts := map[runner.Outcome]int{}
	for _, result := range results {
		counts[result.Outcome]++
	}
	if app.Printer.JSON() {
		_ = app.Printer.Event("summary", map[string]any{"counts": counts, "results": results})
		return
	}
	rows := app.newTable("TASK", "RESULT", "TIME")
	failures := []runner.Result{}
	for _, result := range results {
		if result.Outcome == runner.OutcomeNoOp {
			continue
		}
		rows.Row(result.Task, app.Printer.Paint(runner.StyleFor(result.Outcome), runner.Symbol(result.Outcome)+" "+string(result.Outcome)), runner.FormatDuration(result.DurationMs))
		if result.Failed() && result.Log != "" {
			failures = append(failures, result)
		}
	}
	app.Printer.Line("\n%s", rows.Render())
	parts := []string{}
	for _, outcome := range []runner.Outcome{runner.OutcomeRan, runner.OutcomeRestored, runner.OutcomeStatSkip, runner.OutcomeHashSkip, runner.OutcomeFailed, runner.OutcomeBlocked} {
		if counts[outcome] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[outcome], outcome))
		}
	}
	app.Printer.Line("%s", strings.Join(parts, " · "))
	for _, failure := range failures {
		content, _ := os.ReadFile(failure.Log)
		app.Printer.Line("\n%s %s (%s)\n%s", app.Printer.Paint(styleError, "✗"), failure.Task, displayPath(failure.Log), strings.TrimRight(string(content), "\n"))
	}
}

// checkoutLabel is "main" for the main checkout, or the worktree's path
// relative to it (".claude/worktrees/<slug>").
func checkoutLabel(root string) string {
	clean := filepath.ToSlash(root)
	if index := strings.Index(clean, "/.claude/worktrees/"); index >= 0 {
		return clean[index+1:]
	}
	return "main"
}

func displayPath(path string) string {
	if cwd, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(cwd, path); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
	}
	return path
}

// withSignals cancels the context on SIGINT or SIGTERM and remembers which
// arrived, so the exit code can say (130 or 143).
func withSignals(parent context.Context) (context.Context, func() os.Signal, func()) {
	ctx, cancel := context.WithCancel(parent)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	var got atomic.Value
	go func() {
		select {
		case sig := <-signals:
			got.Store(sig)
			cancel()
		case <-ctx.Done():
		}
	}()
	received := func() os.Signal {
		sig, _ := got.Load().(os.Signal)
		return sig
	}
	return ctx, received, func() { signal.Stop(signals); cancel() }
}

func interrupted(sig os.Signal) error {
	exit := diag.ExitInterrupted
	if sig == syscall.SIGTERM {
		exit = diag.ExitTerminated
	}
	return &diag.Error{Code: diag.CodeInterrupted, Message: "stopped by " + sig.String(), Exit: exit}
}
