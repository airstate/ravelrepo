// Command ravel runs, caches and watches the scripts of a pnpm workspace.
// See https://github.com/airstate/ravelrepo.
package main

import (
	"context"
	"os"

	"github.com/airstate/ravelrepo/internal/cli"
)

func main() {
	os.Exit(int(cli.Execute(context.Background(), os.Args[1:], os.Stdout, os.Stderr)))
}
