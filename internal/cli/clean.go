package cli

import (
	"time"

	"github.com/spf13/cobra"

	"github.com/social-square/ravel/internal/groups"
	"github.com/social-square/ravel/internal/state"
	"github.com/social-square/ravel/internal/workspace"
)

type cleaned struct {
	Task   string `json:"task"`
	Pgid   int    `json:"pgid"`
	Killed bool   `json:"killed"` // SIGINT was not enough
}

func newClean(app *App) *cobra.Command {
	grace := 10 * time.Second
	command := &cobra.Command{
		Use:   "clean",
		Short: "Stop task process groups left behind by a ravel that died",
		Long: "On macOS a killed ravel cannot take its tasks with it (Linux can, through Pdeathsig).\n" +
			"clean stops every recorded group whose ravel has gone. Groups of a live ravel,\n" +
			"such as a running watch, are never touched.",
		Example: "  rav clean\n  rav clean --grace 2s --json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workspace.FindRoot(app.Dir)
			if err != nil {
				return err
			}
			dir := state.Open(root).GroupsDir()
			stopped := []cleaned{}
			for _, record := range groups.Orphans(dir) {
				killed := groups.Stop(record, grace)
				groups.Forget(dir, record)
				stopped = append(stopped, cleaned{Task: record.Task, Pgid: record.Pgid, Killed: killed})
			}
			if app.Printer.JSON() {
				return app.Printer.Document("clean", map[string]any{"stopped": stopped})
			}
			for _, entry := range stopped {
				how := "stopped"
				if entry.Killed {
					how = "killed after " + grace.String()
				}
				app.Printer.Line("✓ %s (group %d) %s", entry.Task, entry.Pgid, how)
			}
			if len(stopped) == 0 {
				app.Printer.Line("nothing to clean")
			}
			return nil
		},
	}
	command.Flags().DurationVar(&grace, "grace", grace, "time between SIGINT and SIGKILL")
	return command
}

// warnAboutOrphans names groups that outlived their ravel, before a run or
// watch starts tasks that may collide with them on a port.
func (app *App) warnAboutOrphans(store *state.Store) {
	orphans := groups.Orphans(store.GroupsDir())
	if len(orphans) == 0 {
		return
	}
	names := ""
	for index, record := range orphans {
		if index > 0 {
			names += ", "
		}
		names += record.Task
	}
	app.Printer.Notice("%s", app.Printer.Paint(styleWarn, "ravel: tasks from an earlier ravel still run ("+names+"); rav clean stops them"))
}
