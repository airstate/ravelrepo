# Migrating from Turborepo

ravel reads a subset of `turbo.json` under new names and adds the keys a watch
needs. Most repos move by renaming the file, removing the keys ravel does not
have, and deciding how each dev server restarts.

## Steps

1. Copy `turbo.json` to `ravel.json`. Replace `$schema` with
   `https://raw.githubusercontent.com/airstate/ravelrepo/main/ravel.schema.json`.
2. Remove the keys marked "not supported" below. ravel rejects an unknown key
   and names its line, so `rav graph build` lists what is left to fix.
3. For each persistent task, choose `restart` and `rerunDependencies` (see
   [Dev servers](#dev-servers)).
4. Compare the graphs. `turbo run <task> --dry=json` and `rav graph <task>
--json` print the same tasks and edges for the same filters.
5. Replace `turbo run` with `rav run` and `turbo watch` with `rav watch` in
   `package.json` scripts and CI. Filters keep their syntax.
6. Add `.ravel/` and `.ravel-cache/` to `.gitignore`.

## Key map

| `turbo.json`                             | `ravel.json`                   | Notes                                                                                                    |
| ---------------------------------------- | ------------------------------ | -------------------------------------------------------------------------------------------------------- |
| `tasks` (`pipeline` in turbo 1)          | `tasks`                        | same keys: `task` or `pkg#task`; a `pkg#task` entry replaces the generic one and is never merged         |
| `dependsOn`                              | `dependsOn`                    | `^task`, `task` and `pkg#task` mean the same                                                             |
| `inputs`                                 | `inputs`                       | globs relative to the package; rename `$TURBO_DEFAULT$` to `$DEFAULT$` (every file git would not ignore) |
| `outputs`                                | `outputs`                      | each glob must start with a literal path (`dist/**`, not `**/dist`)                                      |
| `env`                                    | `env`                          | names whose values enter the hash; `*` wildcards work                                                    |
| `cache: false`                           | `cache: false`                 | always runs                                                                                              |
| –                                        | `cache: "local"`               | skip when up to date, never write the shared cache (large or machine-specific outputs)                   |
| `persistent`                             | `persistent`                   | same meaning; no non-persistent task may depend on one                                                   |
| –                                        | `restart`, `rerunDependencies` | what a watch does to a server when its dependencies change                                               |
| –                                        | `stopGraceMs`                  | SIGINT, then SIGKILL after this many ms (default 10000)                                                  |
| –                                        | `fingerprint`                  | commands whose output enters the hash, such as `go version`                                              |
| `passThroughEnv`, `globalPassThroughEnv` | not needed                     | every variable reaches every task; only `env` changes the hash                                           |
| `globalEnv`, `globalDependencies`        | not supported                  | list the variables in each task's `env`, the files in its `inputs`                                       |
| `outputLogs`, `ui`, `interactive`        | not supported                  | ravel prefixes every line; tasks get stdin from `/dev/null`                                              |
| `interruptible`                          | not needed                     | a watch can restart any persistent task                                                                  |
| `remoteCache`, `--team`, `--token`       | not supported                  | the cache is local, shared by a checkout and its worktrees                                               |
| `envMode`                                | not supported                  | behaves like turbo's `loose` mode                                                                        |
| `daemon`                                 | not needed                     | ravel has no daemon; a watch is one process                                                              |

## CLI map

| turbo                             | ravel                           |
| --------------------------------- | ------------------------------- |
| `turbo run build`                 | `rav run build`                 |
| `turbo run build --filter=web...` | `rav run build --filter=web...` |
| `turbo run build --dry=json`      | `rav run build --dry --json`    |
| `turbo run build --graph`         | `rav graph build`               |
| `turbo run build --force`         | `rav run build --force`         |
| `turbo run build --continue`      | `rav run build --continue`      |
| `turbo run build --concurrency=4` | `rav run build --concurrency=4` |
| `turbo watch dev --filter=api...` | `rav watch dev --filter=api...` |
| `turbo ls`                        | `rav ls`                        |
| `turbo prune`                     | not supported                   |

ravel never infers a filter from the current directory, as turbo does inside a
package directory. Give `--filter` explicitly.

## Dev servers

turbo restarts every persistent task on every change of its dependencies.
ravel asks you, because only you know whether a server reads its dependencies'
output once or watches it:

| Server                                               | `rerunDependencies` | `restart`           |
| ---------------------------------------------------- | ------------------- | ------------------- |
| runs from built `dist` with no watcher of its own    | `true` (default)    | `"swap"`            |
| must free its port before the new one starts         | `true`              | `"stop-first"`      |
| `node --watch dist/…`: notices new files itself      | `true`              | `false`             |
| `next dev`, `vite`: compiles its dependencies itself | `false`             | `false`             |
| runs straight from source, needs a restart on edits  | `false`             | `"swap"` + `inputs` |

`"swap"` keeps the old server running until the dependencies build, so a
failed build leaves the old server up. The new process starts only once the
old process group has exited, so it never meets `EADDRINUSE`.
[config.md](config.md#rerundependencies--restart) has the full matrix.

## Behaviour differences to check

- **Scripts run as `sh -c`**, with `node_modules/.bin` on `PATH`, not through
  `pnpm run`. `pre`/`post` scripts do not run, and `npm_*` variables are not
  set. When ravel prints in colour, it sets `FORCE_COLOR=1` for tasks.
- **No-op nodes.** A task requested in a package without that script still
  applies its `dependsOn`, like turbo's `<NONEXISTENT>` nodes.
- **Outputs are never inputs.** A task's declared outputs are excluded from its
  inputs, so writing them never retriggers a watch.
- **Output roots of one package must not nest.** `dist` and `dist/types` in two
  tasks of the same package are an error; pick one root.
