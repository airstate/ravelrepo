# ravel

ravel is a task runner for **pnpm workspaces**. It runs the `package.json`
scripts of your packages in dependency order, skips the tasks whose inputs did
not change, shares built outputs between a checkout and its git worktrees, and
supervises dev servers.

It reads a Turborepo-style `ravel.json` and accepts turbo's filter syntax, so a
turbo user feels at home. It exists because of one bug: `turbo watch` started
tasks outside the filter you gave it and never stopped them. **ravel only ever
runs the tasks in the graph you selected.**

`ravel` and `rav` are the same program.

```sh
rav run build --filter=@acme/api...        # @acme/api and everything it imports
rav watch dev --filter=@acme/api...        # build, start the servers, react to edits
rav why @acme/api#build                    # why it ran, skipped or came from the cache
```

## Contents

- [Install](#install)
- [Quick start](#quick-start)
- [Commands](#commands)
- [Filters](#filters)
- [How ravel decides to skip a task](#how-ravel-decides-to-skip-a-task)
- [Coming from Turborepo](#coming-from-turborepo)
- [Platform support](#platform-support)
- [Documentation](#documentation)
- [License](#license)

## Install

From npm, pinned in your workspace (no Go needed):

```sh
pnpm add -D -w ravelrepo
pnpm rav --version
```

The `ravelrepo` package installs one prebuilt binary for your platform (macOS
or Linux, x64 or arm64) through an optional dependency,
`@ravelrepo/<os>-<arch>`, and runs no install script. Keep optional
dependencies on (no `--no-optional`).

With Go 1.26 or newer, from source:

```sh
go install github.com/airstate/ravelrepo/cmd/...@latest
```

This installs `ravel` and `rav` into `$(go env GOPATH)/bin`. Make sure that
directory is on your `PATH`. Every [release](https://github.com/airstate/ravelrepo/releases)
also has the binaries as `.tar.gz` files with SHA-256 sums.

- **macOS** watches files with FSEvents, a C API, so the build needs cgo and the
  Xcode command line tools (`xcode-select --install`). Go turns cgo on by
  default when a C compiler is present.
- **Linux** needs no cgo: `CGO_ENABLED=0` builds a static binary.
- To pin one version for a team, see [docs/pinning.md](docs/pinning.md).

Check the install:

```sh
ravel --version
```

## Quick start

ravel works in a directory that holds both `pnpm-workspace.yaml` and
`ravel.json`. Take a workspace with a library, an API that imports it, and a
web app that imports both:

```text
.
├── pnpm-workspace.yaml        packages: ["packages/*", "apps/*"]
├── ravel.json
├── packages/lib               @acme/lib    scripts: build
├── apps/api                   @acme/api    scripts: build, dev       deps: @acme/lib
└── apps/web                   @acme/web    scripts: build, dev       deps: @acme/lib, @acme/api
```

Write a `ravel.json` at the root:

```jsonc
{
    "$schema": "https://raw.githubusercontent.com/airstate/ravelrepo/main/ravel.schema.json",
    "tasks": {
        // Build every workspace dependency first; cache dist/.
        "build": {"dependsOn": ["^build"], "outputs": ["dist/**"]},

        // A dev server needs its dependencies built. When they rebuild with a
        // new result, keep the old server until the build succeeds, then replace it.
        "dev": {"persistent": true, "dependsOn": ["^build"], "restart": "swap"},

        // next dev reloads itself: never rebuild its dependencies, never restart it.
        "@acme/web#dev": {"persistent": true, "rerunDependencies": false},
    },
}
```

Then:

```sh
rav run build                       # builds lib, then api, then web
rav run build                       # skips all three: nothing changed
rav watch dev --filter=@acme/api... # builds lib, starts api; restarts it when lib changes
```

In a second terminal, while the watch runs:

```sh
rav status                          # the watch and each server's state
rav restart api#dev                 # restart one server by hand
```

[docs/getting-started.md](docs/getting-started.md) walks through the same
workspace step by step.

## Commands

Every command prints text for people, or JSON with `--json`, `--output json` or
`RAVEL_OUTPUT=json`. In JSON mode, stdout carries only JSON: one document per
command, or a stream of NDJSON events for `run` and `watch`.

| Command                      | Does                                                                |
| ---------------------------- | ------------------------------------------------------------------- |
| `run <task>...`              | runs tasks in dependency order and skips what is up to date         |
| `watch <task>...`            | starts persistent tasks and re-runs what changes ask for            |
| `status`                     | shows the checkout's watch and the state of each persistent task    |
| `restart <pkg#task>`         | asks the watch to restart one persistent task                       |
| `why <pkg#task>`             | explains the last decision about a task and the fact that caused it |
| `graph <task>...`            | prints each task with the tasks it waits for                        |
| `ls`                         | lists the workspace packages                                        |
| `cache path\|prune\|clear`   | inspects and trims the shared output cache                          |
| `clean`                      | stops task process groups that a dead ravel left behind (macOS)     |
| `completion bash\|zsh\|fish` | prints a shell completion script                                    |

Useful flags of `run`: `--filter`/`-F`, `--concurrency` (default 10),
`--continue`, `--dry`, `--force` and `--no-cache`. Every flag, JSON shape and
error code is in [docs/cli.md](docs/cli.md).

Exit codes: 0 success, 1 a task failed, 2 usage or configuration error, 3 lock
or environment error, 130 SIGINT, 143 SIGTERM.

## Filters

Filters use turbo's syntax and can repeat:

| Selector      | Selects                                                |
| ------------- | ------------------------------------------------------ |
| `pkg`         | that package; globs work (`@acme/web-*`)               |
| `pkg...`      | the package and everything it depends on, transitively |
| `...pkg`      | the package and everything that depends on it          |
| `./path/glob` | the packages whose directory matches (`./apps/*`)      |
| `!<selector>` | removes what the selector matches                      |

With no positive filter, the selection starts from every package. ravel never
infers a filter from the current directory. See [docs/filters.md](docs/filters.md).

## How ravel decides to skip a task

ravel skips a task when neither its inputs nor anything else that can change
its result has changed. Two paths decide this:

1. **The stat path.** When no input file is newer than the task's last
   successful run, and the task definition, environment and dependencies are
   the same, ravel skips the task without reading a file.
2. **The hash path.** Otherwise ravel hashes the inputs (reusing a file's hash
   while its size, times and inode are unchanged). If the hash matches the last
   run, the task is skipped. If the shared cache holds outputs for that hash,
   ravel restores them instead of running the task.

`rav why <pkg#task>` names the path that decided and the fact that caused a
run, for example `input src/auth.ts changed`. Set
`"trustModificationTimes": false` to decide by content alone. The full rules
are in [docs/up-to-date.md](docs/up-to-date.md).

The shared cache serves the main checkout and every git worktree of it, so a
fresh worktree restores the packages its branch did not change
([docs/cache.md](docs/cache.md)).

## Coming from Turborepo

What stays the same:

- `ravel.json` reads like `turbo.json`: `tasks`, `dependsOn` with `^task`,
  `pkg#task` overrides, `inputs` with `$DEFAULT$`, `outputs`, `env`,
  `persistent` and `cache`.
- Filters use the same syntax.
- Task output lines carry the same `pkg:task: ` prefix.

What differs:

- **Watch runs only the selected graph.** A dependent outside your filter never
  starts.
- **Restarts are explicit.** `restart` (`"swap"`, `"stop-first"` or `false`)
  and `rerunDependencies` say what happens to each server when its dependencies
  change. See the matrix in [docs/config.md](docs/config.md#rerundependencies--restart).
- **No remote cache.** The cache is a local directory shared by a checkout and
  its worktrees.
- **pnpm only.** ravel reads `pnpm-workspace.yaml`. It runs each script with
  `sh -c` and `node_modules/.bin` on `PATH`, not through `pnpm run`.
- **Every environment variable passes through.** Only the variables a task
  lists in `env` change its hash.

[docs/migrating-from-turbo.md](docs/migrating-from-turbo.md) maps every
`turbo.json` key.

## Platform support

| Platform | Status    | Notes                                                                       |
| -------- | --------- | --------------------------------------------------------------------------- |
| Linux    | supported | inotify; a `kill -9` of ravel takes its task groups down (`Pdeathsig`)      |
| macOS    | supported | FSEvents; `rav clean` stops groups that a dead ravel left behind            |
| Docker   | supported | Linux in a container, also on a Docker Desktop bind mount; use `init: true` |
| Windows  | no        | ravel relies on process groups and POSIX signals                            |

## Documentation

- [docs/getting-started.md](docs/getting-started.md): a first workspace, step by step.
- [docs/config.md](docs/config.md): every `ravel.json` key, its default, and the `rerunDependencies` × `restart` matrix.
- [docs/cli.md](docs/cli.md): commands, flags, JSON shapes and error codes.
- [docs/filters.md](docs/filters.md): selectors and exclusions.
- [docs/up-to-date.md](docs/up-to-date.md): how ravel decides to skip a task.
- [docs/cache.md](docs/cache.md): the shared cache across checkouts.
- [docs/watch.md](docs/watch.md): cycles, restarts, failures and file-watch backends.
- [docs/migrating-from-turbo.md](docs/migrating-from-turbo.md): from `turbo.json` to `ravel.json`.
- [docs/pinning.md](docs/pinning.md): one ravel version for a whole team.
- [docs/assumptions.md](docs/assumptions.md): the platform facts ravel relies on, with evidence.
- [docs/development.md](docs/development.md) and [CONTRIBUTING.md](CONTRIBUTING.md): working on ravel.

## License

[MIT](LICENSE) © 2026 AirState
