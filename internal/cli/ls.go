package cli

import (
	"charm.land/lipgloss/v2/table"
	"github.com/spf13/cobra"

	"github.com/social-square/ravel/internal/filter"
)

type lsPackage struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func newLs(app *App) *cobra.Command {
	filters := []string{}
	command := &cobra.Command{
		Use:   "ls",
		Short: "List workspace packages",
		Example: "  rav ls\n" +
			"  rav ls --filter=...@social-square/persistence   # persistence and its dependents\n" +
			"  rav ls --json",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ws, _, err := app.Workspace()
			if err != nil {
				return err
			}
			names, err := filter.Select(ws, filters)
			if err != nil {
				return err
			}
			packages := make([]lsPackage, 0, len(names))
			for _, name := range names {
				pkg, _ := ws.Package(name)
				packages = append(packages, lsPackage{Name: pkg.Name, Path: pkg.Dir})
			}
			if app.Printer.JSON() {
				return app.Printer.Document("ls", map[string]any{"packages": packages})
			}
			rows := table.New().Headers("PACKAGE", "PATH")
			for _, pkg := range packages {
				rows.Row(pkg.Name, pkg.Path)
			}
			app.Printer.Line("%s", rows.Render())
			return nil
		},
	}
	command.Flags().StringArrayVarP(&filters, "filter", "F", nil, "select packages: pkg, pkg..., ...pkg, ./path/glob, !pkg (repeatable)")
	return command
}
