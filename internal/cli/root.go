// Package cli wires ravel's commands. Each command file builds one cobra
// command; this file holds what they share.
package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"runtime/debug"
	"strings"

	"charm.land/fang/v2"
	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/airstate/ravelrepo/internal/config"
	"github.com/airstate/ravelrepo/internal/diag"
	"github.com/airstate/ravelrepo/internal/output"
	"github.com/airstate/ravelrepo/internal/workspace"
)

// Version may be set at link time (-ldflags -X); otherwise it comes from the
// module version that `go install …@vX.Y.Z` records.
var Version = ""

func version() string {
	if Version != "" {
		return Version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

// App is the state every command shares.
type App struct {
	Printer *output.Printer
	Stdout  io.Writer
	Stderr  io.Writer
	Dir     string // where ravel was started

	outputFlag string
	noColor    bool
	rawArgs    []string
}

// Workspace finds the checkout root and loads the workspace and config.
func (app *App) Workspace() (*workspace.Workspace, *config.Config, error) {
	root, err := workspace.FindRoot(app.Dir)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := config.Load(root + "/" + config.FileName)
	if err != nil {
		return nil, nil, err
	}
	ws, err := workspace.Load(root)
	if err != nil {
		return nil, nil, err
	}
	return ws, cfg, nil
}

// Execute runs ravel and returns the process exit code.
func Execute(ctx context.Context, args []string, stdout, stderr io.Writer) diag.ExitCode {
	dir, err := os.Getwd()
	if err != nil {
		dir = "."
	}
	return executeIn(ctx, dir, args, stdout, stderr)
}

func executeIn(ctx context.Context, dir string, args []string, stdout, stderr io.Writer) diag.ExitCode {
	app := &App{Stdout: stdout, Stderr: stderr, Dir: dir, rawArgs: args}
	root := newRoot(app)
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	err := fang.Execute(ctx, root,
		fang.WithVersion(version()),
		fang.WithoutManpage(),
		fang.WithErrorHandler(func(_ io.Writer, _ fang.Styles, err error) { app.report(err) }),
	)
	if err == nil {
		return diag.ExitOK
	}
	var failure *diag.Error
	if errors.As(err, &failure) {
		return failure.Exit
	}
	return diag.ExitUsage // cobra's own usage errors
}

func newRoot(app *App) *cobra.Command {
	root := &cobra.Command{
		Use:   "ravel",
		Short: "Run, cache and watch this repo's tasks",
		Long: "ravel runs package.json scripts across the pnpm workspace in dependency order,\n" +
			"skips tasks whose inputs are unchanged, shares built outputs between the main\n" +
			"checkout and its worktrees, and supervises dev servers in watch mode.\n\n" +
			"Every command prints human text or JSON: --output json, or RAVEL_OUTPUT=json.",
		Example: "  rav run build --filter=@social-square/core...\n" +
			"  rav watch dev --filter=@social-square/core...\n" +
			"  rav why @social-square/core#build\n" +
			"  RAVEL_OUTPUT=json rav ls",
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error { return app.setUp() },
	}
	root.PersistentFlags().StringVar(&app.outputFlag, "output", "", "output format: human or json (default from RAVEL_OUTPUT, else human)")
	root.PersistentFlags().BoolVar(&app.noColor, "no-color", false, "disable colour (NO_COLOR is honoured too)")
	root.PersistentFlags().Lookup("output").NoOptDefVal = ""
	jsonFlag := root.PersistentFlags().Bool("json", false, "shorthand for --output json")
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		if *jsonFlag && app.outputFlag == "" {
			app.outputFlag = "json"
		}
		return app.setUp()
	}
	root.AddCommand(newLs(app), newRun(app), newWatch(app), newStatus(app), newRestart(app), newWhy(app), newGraph(app), newCache(app), newClean(app))
	return root
}

func (app *App) setUp() error {
	_, noColorEnv := os.LookupEnv("NO_COLOR")
	isTTY := false
	if file, ok := app.Stdout.(*os.File); ok {
		isTTY = term.IsTerminal(file.Fd())
	}
	mode, color, err := output.Resolve(output.Settings{
		Flag:    app.outputFlag,
		Env:     os.Getenv("RAVEL_OUTPUT"),
		NoColor: app.noColor || noColorEnv,
		IsTTY:   isTTY,
	})
	if err != nil {
		app.Printer = &output.Printer{Out: app.Stdout, Err: app.Stderr, Mode: output.ModeHuman}
		return err
	}
	app.Printer = &output.Printer{Out: app.Stdout, Err: app.Stderr, Mode: mode, Color: color, Now: nowFunc}
	return nil
}

func (app *App) report(err error) {
	if app.Printer == nil {
		// cobra rejects bad flags and arguments before setUp runs, so the
		// mode comes from the raw arguments and RAVEL_OUTPUT here.
		mode := output.ModeHuman
		if jsonRequested(app.rawArgs, os.Getenv("RAVEL_OUTPUT")) {
			mode = output.ModeJSON
		}
		app.Printer = &output.Printer{Out: app.Stdout, Err: app.Stderr, Mode: mode, Now: nowFunc}
	}
	failure := diag.As(err)
	if failure.Code == diag.CodeInterrupted && !app.Printer.JSON() {
		app.Printer.Notice("%s", app.Printer.Paint(styleMuted, "ravel: "+failure.Message))
		return
	}
	var plain *diag.Error
	if !errors.As(err, &plain) {
		failure = diag.New(diag.CodeUsage, "%v", err).WithSuggestion("run with --help to see the usage")
	}
	app.Printer.Error(failure)
}

// jsonRequested finds --json, --output json or --output=json in raw
// arguments, else RAVEL_OUTPUT=json. A flag wins over the environment.
func jsonRequested(args []string, env string) bool {
	for index, arg := range args {
		switch {
		case arg == "--":
			return env == "json"
		case arg == "--json", arg == "--output=json":
			return true
		case strings.HasPrefix(arg, "--output="):
			return false
		case arg == "--output" && index+1 < len(args):
			return args[index+1] == "json"
		}
	}
	return env == "json"
}
