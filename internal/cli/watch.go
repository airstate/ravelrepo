package cli

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/social-square/ravel/internal/cache"
	"github.com/social-square/ravel/internal/config"
	"github.com/social-square/ravel/internal/diag"
	"github.com/social-square/ravel/internal/runner"
	"github.com/social-square/ravel/internal/state"
	"github.com/social-square/ravel/internal/watch"
	"github.com/social-square/ravel/internal/watch/backend"
)

type watchFlags struct {
	filters     []string
	concurrency int
	noCache     bool
	debounceMs  int
}

func newWatch(app *App) *cobra.Command {
	flags := watchFlags{}
	command := &cobra.Command{
		Use:   "watch <task>...",
		Short: "Start persistent tasks and re-run what their configuration asks for on change",
		Long: "watch builds every dependency of the selected persistent tasks once, starts them, and\n" +
			"then reacts to file changes. Only tasks in the selected graph ever run or restart.\n" +
			"Each task's rerunDependencies and restart keys decide what a change does.",
		Example: "  rav watch dev --filter=@social-square/core...\n" +
			"  rav watch dev --filter=@social-square/core... --filter=@social-square/app...\n" +
			"  RAVEL_OUTPUT=json rav watch dev --filter=@social-square/core...   # NDJSON events",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, tasks []string) error {
			return app.watch(cmd.Context(), tasks, flags, cmd.Flags().Changed("debounce"))
		},
	}
	command.Flags().StringArrayVarP(&flags.filters, "filter", "F", nil, "select packages: pkg, pkg..., ...pkg, ./path/glob, !pkg (repeatable)")
	command.Flags().IntVar(&flags.concurrency, "concurrency", runner.DefaultConcurrency, "non-persistent tasks to run at once")
	command.Flags().BoolVar(&flags.noCache, "no-cache", false, "neither read nor write the shared cache")
	command.Flags().IntVar(&flags.debounceMs, "debounce", config.DefaultDebounceMs, "ms of quiet after the last change before a cycle (default from RAVEL_DEBOUNCE_MS, else watch.debounceMs)")
	return command
}

func (app *App) watch(ctx context.Context, tasks []string, flags watchFlags, debounceSet bool) error {
	ws, cfg, err := app.Workspace()
	if err != nil {
		return err
	}
	debounce, err := debounceFor(flags.debounceMs, debounceSet, cfg)
	if err != nil {
		return err
	}
	watcher, err := backend.New()
	if err != nil {
		return diag.New(diag.CodeEnvironment, "cannot watch files: %v", err).
			WithSuggestion("on Linux, raise fs.inotify.max_user_instances or max_user_watches")
	}
	defer watcher.Close()
	store := state.Open(ws.Root)
	app.warnAboutOrphans(store)
	if os.Getpid() == 1 {
		app.Printer.Notice("%s", app.Printer.Paint(styleWarn, "ravel: running as PID 1; give the container an init (compose: init: true) so stray zombies are reaped"))
	}
	label, cacheDir := checkoutLabel(ws.Root), cacheDirFor(ws.Root, cfg.Cache.Dir)
	app.Printer.Notice("%s", app.Printer.Paint(styleMuted, fmt.Sprintf("ravel · watch · checkout %s · cache %s · debounce %s", label, displayPath(cacheDir), debounce)))

	signalCtx, received, stop := withSignals(ctx)
	defer stop()
	engine := &watch.Engine{
		Root: ws.Root, Tasks: tasks, Filters: flags.filters, Store: store,
		Cache: &cache.Cache{Dir: cacheDir}, Printer: app.Printer, Environ: os.Environ(),
		Backend: watcher, Debounce: debounce,
		Options: runner.Options{Concurrency: flags.concurrency, NoCache: flags.noCache, Label: label, ForceColor: app.Printer.Color},
	}
	if err := engine.Run(signalCtx); err != nil {
		return err
	}
	if signal := received(); signal != nil {
		return interrupted(signal)
	}
	return nil
}

// debounceFor applies the precedence: --debounce, RAVEL_DEBOUNCE_MS,
// watch.debounceMs, the default.
func debounceFor(flagMs int, flagSet bool, cfg *config.Config) (time.Duration, error) {
	milliseconds := config.DefaultDebounceMs
	if cfg.Watch.DebounceMs != nil {
		milliseconds = *cfg.Watch.DebounceMs
	}
	if fromEnv := os.Getenv("RAVEL_DEBOUNCE_MS"); fromEnv != "" {
		parsed, err := strconv.Atoi(fromEnv)
		if err != nil || parsed < 0 {
			return 0, diag.New(diag.CodeUsage, "RAVEL_DEBOUNCE_MS=%q is not a whole number of milliseconds", fromEnv)
		}
		milliseconds = parsed
	}
	if flagSet {
		if flagMs < 0 {
			return 0, diag.New(diag.CodeUsage, "--debounce must be 0 or more")
		}
		milliseconds = flagMs
	}
	return time.Duration(milliseconds) * time.Millisecond, nil
}
