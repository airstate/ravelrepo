# ravel.json

One file at the repo root, JSON with comments and trailing commas. Point
`$schema` at the published schema for completion and inline docs
in an editor. An unknown key or a duplicate key is an error that names the file
and line, with a suggestion for a likely typo:

```text
error: config.unknown_key: ravel.json:12: tasks.build.output — did you mean "outputs"?
```

ravel finds the root as the nearest directory above the working directory that
holds both `pnpm-workspace.yaml` and `ravel.json`. Worktrees nest inside the
main checkout, so a worktree finds its own root.

## Top level

| Key                      | Default                        | Meaning                                                                                                                                |
| ------------------------ | ------------------------------ | -------------------------------------------------------------------------------------------------------------------------------------- |
| `tasks`                  | –                              | the task definitions                                                                                                                   |
| `cache.dir`              | `<main checkout>/.ravel-cache` | the shared cache; a relative path is relative to the **main** checkout                                                                 |
| `cache.maxSizeMB`        | 10240                          | eviction limit                                                                                                                         |
| `watch.debounceMs`       | 200                            | quiet time after the last change of a burst before a cycle; `--debounce` and `RAVEL_DEBOUNCE_MS` override it                           |
| `trustModificationTimes` | `true`                         | `false` decides by content alone: no stat path, no memo, every input hashed on every run ([up-to-date.md](up-to-date.md#content-only)) |

Every environment variable passes through to every task. Only the variables a
task lists in `env` change its hash.

## Tasks

A key is a script name (`build`), which applies to every package with that
script, or `pkg#task` (`@acme/web#build`), which **replaces** the
generic definition for that package. The two are never merged.

| Key                 | Applies to     | Default         | Meaning                                                                                                                                                                                                                 |
| ------------------- | -------------- | --------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `dependsOn`         | all            | `[]`            | `^task`: that task in every workspace dependency (dependencies, devDependencies, optionalDependencies); `task`: the same package; `pkg#task`                                                                            |
| `inputs`            | all            | `["$DEFAULT$"]` | globs relative to the package; `$DEFAULT$` is every file git would not ignore; `!` excludes; declared outputs are always excluded                                                                                       |
| `outputs`           | non-persistent | `[]`            | globs; each must start with a literal directory or file; the literal leading path is its **output root** (`dist` for `dist/**`, `tmp/x` for `tmp/x`). Roots of one package's tasks must be equal or apart, never nested |
| `env`               | all            | `[]`            | variable names whose values enter the hash; `*` wildcards (`NEXT_PUBLIC_*`)                                                                                                                                             |
| `fingerprint`       | all            | `[]`            | commands whose stdout enters the hash, run once per invocation (`go version`)                                                                                                                                           |
| `cache`             | non-persistent | `true`          | `true`: skip when up to date and use the shared cache; `"local"`: skip when up to date, never share; `false`: always run                                                                                                |
| `persistent`        | –              | `false`         | a long-running task; it takes no concurrency slot, and no non-persistent task may depend on it                                                                                                                          |
| `rerunDependencies` | persistent     | `true`          | in watch, re-run the task's transitive dependencies when their inputs change; `false`: run them once at start                                                                                                           |
| `restart`           | persistent     | `false`         | `"swap"`: keep the old process until the dependencies succeed, then replace it; `"stop-first"`: stop, rebuild, start; `false`: never restart                                                                            |
| `stopGraceMs`       | persistent     | 10000           | SIGINT, then SIGKILL after this many ms                                                                                                                                                                                 |

On a persistent task, `outputs` and `cache` are errors. Its own `inputs` are
allowed only with `rerunDependencies: false` and a `restart` mode (row 4 below).

A requested task in a package without that script is a **no-op node**: it runs
nothing, but its `dependsOn` still applies. So `rav watch dev
--filter=@acme/web...` still builds `build:no-check` in every package
`@acme/web` imports, even those with no `dev` script (turbo's `<NONEXISTENT>` nodes).

## package.json

ravel reads each workspace package's `name`, `scripts`, `dependencies`,
`devDependencies` and `optionalDependencies`. A package with no `name`, or with
`"ravel": {"internal": true}`, is left out of the graph, so a tooling package
(such as a [version-pinning shim](pinning.md)) never gets tasks.

## rerunDependencies × restart

`restart` decides what happens to a running server; `rerunDependencies` decides
whether ravel re-runs what it depends on. They are independent, because ravel
cannot know whether a server reads its dependencies' output once or watches it.

| `rerunDependencies` | `restart`                 | A restart happens when                          | Typical server                                            |
| ------------------- | ------------------------- | ----------------------------------------------- | --------------------------------------------------------- |
| `true`              | `"swap"` / `"stop-first"` | a dependency task's **hash** changed this cycle | an API server run from `dist`, a compiled Go binary       |
| `true`              | `false`                   | never; the process notices the new files itself | a server under `node --watch dist/…`                      |
| `false`             | `false`                   | never                                           | `next dev`, `vite`: dev servers with their own hot reload |
| `false`             | `"swap"` / `"stop-first"` | one of the task's own `inputs` changed          | a server run straight from source                         |

A dependency that re-runs to the same hash (a `touch`, an edit outside its
inputs such as a `_test.go` file) restarts nothing. `rav restart <pkg#task>`
restarts any persistent task, `restart: false` ones included.

## Examples

```jsonc
{
    "$schema": "https://raw.githubusercontent.com/airstate/ravelrepo/main/ravel.schema.json",
    "tasks": {
        "build:no-check": {
            "dependsOn": ["^build:no-check"],
            "outputs": ["dist/**"],
        },
        "dev": {"persistent": true, "dependsOn": ["build:no-check"]},
        // Runs from dist with no watcher of its own.
        "@acme/api#dev": {
            "persistent": true,
            "dependsOn": ["build:no-check"],
            "restart": "swap",
        },
        // Reloads itself; needs nothing built.
        "@acme/web#dev": {
            "persistent": true,
            "rerunDependencies": false,
        },
        // A Go binary: the toolchain version invalidates it.
        "@acme/search#build:no-check": {
            "inputs": [
                "**/*.go",
                "!**/*_test.go",
                "go.mod",
                "go.sum",
                "!tmp/**",
            ],
            "outputs": ["tmp/server"],
            "fingerprint": ["go version"],
            "cache": "local",
        },
    },
}
```
