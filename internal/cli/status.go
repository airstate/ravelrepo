package cli

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/social-square/ravel/internal/diag"
	"github.com/social-square/ravel/internal/state"
	"github.com/social-square/ravel/internal/watch"
	"github.com/social-square/ravel/internal/workspace"
)

type statusWatch struct {
	watch.Status
	Alive bool `json:"alive"`
	Here  bool `json:"here"` // the environment this rav runs in
}

func newStatus(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the watch running in this checkout and its persistent tasks",
		Long: "status reads every environment's watch.json in this checkout (the macOS host and the\n" +
			"container keep separate state), so it also names a watch it cannot reach directly.",
		Example: "  rav status\n  rav status --json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workspace.FindRoot(app.Dir)
			if err != nil {
				return err
			}
			watches := liveWatches(root)
			if app.Printer.JSON() {
				return app.Printer.Document("status", map[string]any{"checkout": checkoutLabel(root), "watches": watches})
			}
			app.printStatus(root, watches)
			return nil
		},
	}
}

func liveWatches(root string) []statusWatch {
	now := time.Now()
	found := []statusWatch{}
	for _, status := range watch.ReadStatuses(root) {
		found = append(found, statusWatch{Status: status, Alive: status.Alive(now), Here: status.Environment == state.Environment()})
	}
	return found
}

func (app *App) printStatus(root string, watches []statusWatch) {
	shown := 0
	for _, entry := range watches {
		if !entry.Alive {
			continue
		}
		shown++
		app.Printer.Line("%s %s · pid %d · up %s · %d watches · %d cycles",
			app.Printer.Paint(styleStrong, "watch in "+entry.Environment), checkoutLabel(root), entry.PID,
			time.Since(entry.StartedAt).Round(time.Second), entry.Watches, entry.Cycles)
		if !entry.Here {
			app.Printer.Line("%s", app.Printer.Paint(styleMuted, "  another environment: run rav there, e.g. docker compose exec mono rav status"))
		}
		rows := app.newTable("TASK", "STATE", "UPTIME", "LAST RESTART", "LAST ERROR")
		for _, task := range entry.Tasks {
			rows.Row(task.Task, task.State, uptime(task.UptimeMs), describeEvent(task.LastRestart), describeEvent(task.LastError))
		}
		app.Printer.Line("%s", rows.Render())
	}
	if shown == 0 {
		app.Printer.Line("no watch is running in %s", checkoutLabel(root))
	}
}

func uptime(milliseconds int64) string {
	if milliseconds == 0 {
		return "–"
	}
	return (time.Duration(milliseconds) * time.Millisecond).Round(time.Second).String()
}

func describeEvent(happened *watch.Event) string {
	if happened == nil {
		return "–"
	}
	return fmt.Sprintf("%s ago: %s", time.Since(happened.At).Round(time.Second), happened.Message)
}

func newRestart(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "restart <pkg#task>",
		Short: "Ask the running watch to restart one persistent task",
		Long: "restart works on every persistent task, including restart: false ones (next dev),\n" +
			"and on a task that exited on its own.",
		Example: "  rav restart @social-square/app#dev",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workspace.FindRoot(app.Dir)
			if err != nil {
				return err
			}
			target, err := findWatch(root)
			if err != nil {
				return err
			}
			task, err := resolveTask(args[0], target.Tasks)
			if err != nil {
				return err
			}
			if err := watch.RequestRestart(state.Open(root), task, target.PID); err != nil {
				return diag.New(diag.CodeWatchNotRunning, "cannot reach the watch (pid %d): %v", target.PID, err)
			}
			if app.Printer.JSON() {
				return app.Printer.Document("restart", map[string]any{"task": task, "requested": true})
			}
			app.Printer.Line("↻ restart of %s requested; rav status shows it", task)
			return nil
		},
	}
}

// findWatch is the live watch in this environment, or an error that says
// where the watch is.
func findWatch(root string) (statusWatch, error) {
	for _, entry := range liveWatches(root) {
		if entry.Alive && entry.Here {
			return entry, nil
		}
		if entry.Alive {
			return statusWatch{}, diag.New(diag.CodeWatchNotRunning, "the watch for this checkout runs in %s, not here", entry.Environment).
				WithSuggestion("run it there: docker compose exec mono rav restart …")
		}
	}
	return statusWatch{}, diag.New(diag.CodeWatchNotRunning, "no watch is running in %s", checkoutLabel(root)).
		WithSuggestion("start one: rav watch dev --filter=<pkg>...")
}

// resolveTask accepts a full ID, or a short one that names exactly one
// task (core#dev for @social-square/core#dev).
func resolveTask(name string, tasks []watch.ServerStatus) (string, error) {
	ids := []string{}
	matches := []string{}
	for _, task := range tasks {
		ids = append(ids, task.Task)
		if task.Task == name {
			return name, nil
		}
		if len(task.Task) > len(name) && task.Task[len(task.Task)-len(name)-1:] == "/"+name {
			matches = append(matches, task.Task)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	return "", diag.New(diag.CodeTaskNotFound, "the watch runs no persistent task %q", name).
		WithSuggestion("%s", diag.DidYouMean(name, ids))
}
