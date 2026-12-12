# Getting started

This walkthrough builds a three-package pnpm workspace, runs its builds, and
starts a dev server under `rav watch`. Every output below comes from a real
run. Install ravel first ([README](../README.md#install)).

## 1. The workspace

ravel needs a directory with both `pnpm-workspace.yaml` and `ravel.json`. It
searches upward from the current directory for the nearest one, so you can run
it from any package.

```text
.
├── pnpm-workspace.yaml
├── package.json
├── ravel.json
├── packages/lib     @acme/lib   build
├── apps/api         @acme/api   build, dev   depends on @acme/lib
└── apps/web         @acme/web   build, dev   depends on @acme/lib and @acme/api
```

```yaml
# pnpm-workspace.yaml
packages:
    - 'packages/*'
    - 'apps/*'
```

ravel reads the dependency edges from each `package.json`
(`dependencies`, `devDependencies` and `optionalDependencies`) when the
dependency is another workspace package:

```json
{
    "name": "@acme/api",
    "scripts": {
        "build": "tsc -p .",
        "dev": "node --enable-source-maps dist/main.js"
    },
    "dependencies": {"@acme/lib": "workspace:*"}
}
```

`rav ls` shows what ravel found:

```text
$ rav ls
╭───────────┬──────────────╮
│ PACKAGE   │ PATH         │
├───────────┼──────────────┤
│ @acme/api │ apps/api     │
│ @acme/lib │ packages/lib │
│ @acme/web │ apps/web     │
╰───────────┴──────────────╯
```

## 2. ravel.json

```jsonc
{
    "$schema": "https://raw.githubusercontent.com/airstate/ravelrepo/main/ravel.schema.json",
    "tasks": {
        "build": {"dependsOn": ["^build"], "outputs": ["dist/**"]},
        "dev": {"persistent": true, "dependsOn": ["^build"], "restart": "swap"},
        "@acme/web#dev": {"persistent": true, "rerunDependencies": false},
    },
}
```

- `build` applies to every package with a `build` script. `^build` means "the
  `build` of every workspace package I depend on". `dist/**` is what the task
  writes, so ravel can check it and cache it.
- `dev` is persistent: a long-running server. `restart: "swap"` replaces the
  server when one of its dependencies rebuilds with a new result.
- `@acme/web#dev` replaces the generic `dev` for one package. A key with `#` is
  never merged with the generic one. Here it says that the web dev server
  reloads itself, so ravel neither rebuilds its dependencies nor restarts it.

The `$schema` line gives completion and inline docs in an editor.
[config.md](config.md) lists every key.

## 3. Run, then run again

```text
$ rav run build
ravel · checkout main · cache .ravel-cache
@acme/lib:build: ▶ output dist/** is missing
@acme/lib:build: ✓ ran · output dist/** is missing · 53ms
@acme/api:build: ▶ output dist/** is missing
@acme/api:build: ✓ ran · output dist/** is missing · 43ms
@acme/web:build: ▶ output dist/** is missing
@acme/web:build: ✓ ran · output dist/** is missing · 46ms
...
3 ran
```

Each line starts with `package:task:`. The text after `▶` is the reason the
task ran. A second run changes nothing, so every task is skipped without
reading a file:

```text
$ rav run build
@acme/lib:build: = stat-skip · up to date (stat path) · 1ms
@acme/api:build: = stat-skip · up to date (stat path)
@acme/web:build: = stat-skip · up to date (stat path)
3 stat-skip
```

Edit the library and run again. The change moves down the graph:

```text
$ echo 'export const v = 2' > packages/lib/src/index.ts
$ rav run build
@acme/lib:build: ✓ ran · input src/index.ts changed · 48ms
@acme/api:build: ✓ ran · dependency @acme/lib#build changed · 43ms
@acme/web:build: ✓ ran · dependency @acme/api#build changed · 45ms
```

`rav why` repeats the last decision about one task and points at its log:

```text
$ rav why @acme/api#build
@acme/api#build: ran ← dependency @acme/lib#build changed
  0s ago · log .ravel/darwin-arm64/logs/@acme__api--build.log
```

[up-to-date.md](up-to-date.md) explains every decision.

## 4. Select with filters

```sh
rav run build --filter=@acme/api       # api's build, after lib's (^build)
rav run build --filter=...@acme/lib    # lib and everything that depends on it
rav run build --filter=!@acme/web      # every package but web
rav run build --dry                    # the plan, without running it
```

[filters.md](filters.md) has every selector.

## 5. Watch

```text
$ rav watch dev --filter=@acme/api...
ravel · watch · checkout main · cache .ravel-cache · debounce 200ms
@acme/lib:build: = stat-skip · up to date (stat path)
@acme/api:dev: api listening
```

The filter `@acme/api...` selects api and what it depends on. ravel builds
lib, then starts api's server. `@acme/web` depends on lib too, but it is not in
the graph, so it never starts, even when lib rebuilds.

Edit the library while the watch runs:

```text
@acme/lib:build: ▶ input src/index.ts changed
@acme/lib:build: ✓ ran · input src/index.ts changed · 53ms
@acme/api:dev: ↻ restarted (8ms) ← @acme/lib#build: input src/index.ts changed
@acme/api:dev: api listening
```

From a second terminal in the same checkout:

```text
$ rav status
watch in main · pid 8375 · up 3s · 5 watches · 0 cycles
╭───────────────┬─────────┬────────┬──────────────┬────────────╮
│ TASK          │ STATE   │ UPTIME │ LAST RESTART │ LAST ERROR │
├───────────────┼─────────┼────────┼──────────────┼────────────┤
│ @acme/api#dev │ running │ 3s     │ –            │ –          │
╰───────────────┴─────────┴────────┴──────────────┴────────────╯

$ rav restart api#dev
↻ restart of @acme/api#dev requested; rav status shows it
```

`api#dev` is a short form; ravel accepts it when it names exactly one task.
Ctrl-C stops every server's process group and exits with 130.

[watch.md](watch.md) covers cycles, failures and config reloads.

## 6. Worktrees share one cache

A git worktree of the same repo uses the main checkout's cache, so it restores
what it did not change instead of building it:

```text
$ git worktree add ../feature -b feature && cd ../feature
$ rav run build
@acme/lib#build │ ↺ restored │ 19ms
```

[cache.md](cache.md) describes what is shared and how it is evicted.

## 7. JSON for scripts and agents

Every command speaks JSON. `run` and `watch` print one NDJSON event per line:

```sh
RAVEL_OUTPUT=json rav run build | jq -c 'select(.type == "task_finished") | {task, result}'
rav ls --json | jq -r '.packages[].name'
```

[cli.md](cli.md) lists every document and event shape.

## Add these to .gitignore

```gitignore
.ravel/
.ravel-cache/
```

`.ravel/` holds per-checkout state (stamps, logs). `.ravel-cache/` is the
shared cache in the main checkout.
