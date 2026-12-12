package cli

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/airstate/ravelrepo/internal/diag"
	"github.com/airstate/ravelrepo/internal/watch"
	"github.com/airstate/ravelrepo/internal/workspace"
)

func newStatus(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the watch running in this checkout and its persistent tasks",
		Long: "status asks the checkout's watch over its control socket. When the watch runs in a\n" +
			"container, run status in that container too, e.g. docker compose exec dev rav status.",
		Example: "  rav status\n  rav status --json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workspace.FindRoot(app.Dir)
			if err != nil {
				return err
			}
			status, err := watch.ReadStatus(root)
			running := err == nil
			if app.Printer.JSON() {
				document := map[string]any{"checkout": checkoutLabel(root), "running": running}
				if running {
					document["watch"] = status
				}
				return app.Printer.Document("status", document)
			}
			if !running {
				app.Printer.Line("no watch is running in %s", checkoutLabel(root))
				return nil
			}
			app.Printer.Line("%s · pid %d · up %s · %d watches · %d cycles",
				app.Printer.Paint(styleStrong, "watch in "+checkoutLabel(root)), status.PID,
				time.Since(status.StartedAt).Round(time.Second), status.Watches, status.Cycles)
			rows := app.newTable("TASK", "STATE", "UPTIME", "LAST RESTART", "LAST ERROR")
			for _, task := range status.Tasks {
				rows.Row(task.Task, task.State, uptime(task.StartedAt), describeEvent(task.LastRestart), describeEvent(task.LastError))
			}
			app.Printer.Line("%s", rows.Render())
			return nil
		},
	}
}

func uptime(started time.Time) string {
	if started.IsZero() {
		return "–"
	}
	return time.Since(started).Round(time.Second).String()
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
		Example: "  rav restart @acme/web#dev",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workspace.FindRoot(app.Dir)
			if err != nil {
				return err
			}
			status, err := watch.ReadStatus(root)
			if err != nil {
				return diag.New(diag.CodeWatchNotRunning, "no watch is running in %s", checkoutLabel(root)).
					WithSuggestion("start one: rav watch dev --filter=<pkg>...")
			}
			task, err := resolveTask(args[0], status.Tasks)
			if err != nil {
				return err
			}
			if err := watch.RequestRestart(root, task); err != nil {
				return err
			}
			if app.Printer.JSON() {
				return app.Printer.Document("restart", map[string]any{"task": task, "requested": true})
			}
			app.Printer.Line("↻ restart of %s requested; rav status shows it", task)
			return nil
		},
	}
}

// resolveTask accepts a full ID, or a short one that names exactly one
// task (api#dev for @acme/api#dev).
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
