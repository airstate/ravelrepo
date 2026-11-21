# ravel

ravel runs this repo's `package.json` scripts across the pnpm workspace in
dependency order, skips the ones whose inputs did not change, and supervises
dev servers. It replaced Turborepo because `turbo watch` started tasks outside
its filter and never stopped them; ravel only ever runs tasks in the graph you
selected.

`rav` and `ravel` are the same binary.

## Getting it

There is nothing to install. `tools/ravel` is a workspace package whose `bin`
is a shim, `bin/ravel.sh`, so after `pnpm install` the commands
`node_modules/.bin/rav` and `pnpm rav` work. The first call builds ravel from
this directory's Go source and prints `ravel: building <key>`. Later calls reuse
that binary until the source, the Go version or the platform changes.

- The binary is stored at `$RAVEL_CACHE_DIR/bin/<key>/ravel`, else at
  `<main checkout>/.ravel-cache/bin/<key>/ravel`, so the main checkout and
  every worktree share one build.
- Building needs the Go version in `go.mod` or newer. The first build downloads
  ravel's modules into Go's module cache, verified against `go.sum`.
- Without an install, run the shim directly: `sh tools/ravel/bin/ravel.sh ls`.

## Commands

Every command prints text for people, or JSON with `--json`, `--output json`
or `RAVEL_OUTPUT=json`. In JSON mode, stdout carries only JSON: one document
per command, or NDJSON events for `run` and `watch`.

```sh
rav run build --filter=@social-square/core...      # core and everything it imports
rav run test --filter=!@social-square/db-tests     # every package but one
rav run typecheck --dry                            # the plan, without running it
rav watch dev --filter=@social-square/core... --filter=@social-square/app...
rav status                                         # the watch and its servers
rav restart @social-square/app#dev                 # restart one server (even next dev)
rav why @social-square/core#build                  # why it ran, skipped or was restored
rav graph dev --filter=@social-square/core         # what each task waits for
rav ls --json                                      # packages: name and path
rav cache path | prune | clear                     # the shared output cache
rav clean                                          # stop tasks a dead ravel left behind
rav completion zsh                                 # shell completion
```

Filters use turbo's syntax: `pkg`, `pkg...` (with its dependencies), `...pkg`
(with its dependents), `./path/glob`, and `!` in front of any of them to
exclude. With only exclusions, the selection starts from every package.

Exit codes: 0 success, 1 a task failed, 2 usage or config error, 3 lock or
environment error, 130 SIGINT, 143 SIGTERM.

## Configuration

`ravel.json` at the repo root, JSON with comments, described by
[ravel.schema.json](ravel.schema.json). A minimal task set:

```jsonc
{
    "$schema": "./tools/ravel/ravel.schema.json",
    "tasks": {
        "build": {"dependsOn": ["^build"], "outputs": ["dist/**"]},
        "test": {"dependsOn": ["build"], "cache": false},
        "dev": {"persistent": true, "dependsOn": ["build"], "restart": "swap"},
        // next dev reloads itself: never rebuild its dependencies, never restart it.
        "@social-square/app#dev": {
            "persistent": true,
            "rerunDependencies": false,
        },
    },
}
```

## Docs

- [docs/config.md](docs/config.md): every key, its default, and the
  `rerunDependencies` × `restart` matrix.
- [docs/cli.md](docs/cli.md): commands, flags, every JSON shape, error codes.
- [docs/filters.md](docs/filters.md): selectors and exclusions.
- [docs/up-to-date.md](docs/up-to-date.md): how ravel decides to skip a task.
- [docs/cache.md](docs/cache.md): the shared cache across checkouts.
- [docs/watch.md](docs/watch.md): cycles, restarts, failures and backends.
- [docs/development.md](docs/development.md): working on ravel itself.
- [docs/assumptions.md](docs/assumptions.md): the platform facts ravel relies
  on, and the evidence for each one.
