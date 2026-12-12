// Command ravel is this repo's task runner. See tools/ravel/README.md.
package main

import (
	"context"
	"os"

	"github.com/airstate/ravelrepo/internal/cli"
)

func main() {
	os.Exit(int(cli.Execute(context.Background(), os.Args[1:], os.Stdout, os.Stderr)))
}
