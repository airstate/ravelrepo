# Commands

`rav` and `ravel` are one binary. Every command's `--help` shows examples from
this repo.

| Command                      | Does                                                                                   |
| ---------------------------- | -------------------------------------------------------------------------------------- |
| `run <task>...`              | runs tasks in dependency order, skipping what is up to date                            |
| `watch <task>...`            | starts persistent tasks and reacts to changes ([watch.md](watch.md))                   |
| `status`                     | the checkout's watch and each persistent task's state                                  |
| `restart <pkg#task>`         | asks the watch to restart one persistent task; `core#dev` is accepted when unambiguous |
| `why <pkg#task>`             | the last decision about a task and the fact that decided it                            |
| `graph <task>...`            | each task with what it waits for                                                       |
| `ls`                         | workspace packages: name and path                                                      |
| `cache path\|prune\|clear`   | the shared cache ([cache.md](cache.md))                                                |
| `clean`                      | stops task groups whose ravel died (macOS; Linux kills them itself)                    |
| `completion bash\|zsh\|fish` | shell completion                                                                       |

Flags of `run`: `--filter`/`-F` (repeatable, [filters.md](filters.md)),
`--concurrency` (default 10; persistent tasks take no slot), `--continue` (keep
running independent tasks after a failure), `--dry` (print the plan), `--force`
(ignore stamps and the cache, still record results), `--no-cache` (neither read
nor write the shared cache). `watch` takes `--filter`, `--concurrency`,
`--no-cache` and `--debounce <ms>`.

## Output

`--output human|json`, or `--json`, else `RAVEL_OUTPUT`, else human. Colour
only on a terminal; `NO_COLOR` and `--no-color` turn it off. Nothing ever
prompts.

Human output prefixes each task's lines as turbo does, `pkg:task: `, and ends a
run with a table. Each run starts with a line that names the checkout and the
cache:

```text
ravel · checkout .claude/worktrees/foo · cache /app/.ravel-cache
@social-square/core:build: ↺ restored · restored from the shared cache (built in main) · 1.2s
@social-square/core:dev: ↻ restarted (61ms) ← @social-square/core#build:no-check: input src/auth.mts changed
```

In JSON mode, stdout carries only JSON, and any other line goes to stderr.

- A one-shot command prints one document, with `"schema": "ravel/<kind>@1"`:
  `ls` (`packages: [{name, path}]`), `plan` (`run --dry`: `tasks: [{task,
package, dir, command, dependencies, persistent}]`), `why` (`task, decision,
cause, restoredFrom, hash, at, log`), `graph` (`roots, nodes: [{task,
package, command, persistent}], edges: [{from, to}]` where `from` waits for
  `to`), `status` (`checkout, running, watch`), `restart` (`task, requested`),
  `cache` (`dir, entries, bytes, maxBytes, deleted`), `clean` (`stopped:
[{task, pgid, killed}]`).
- `run` and `watch` print NDJSON events, each with `schema`, `type` and `at`:

| `type`              | Fields                                         |
| ------------------- | ---------------------------------------------- |
| `task_started`      | `task`, `decision`                             |
| `task_output`       | `task`, `stream` (`stdout`/`stderr`), `line`   |
| `task_finished`     | `task`, `result`, `durationMs`, `cause`, `log` |
| `restarted`         | `task`, `cause`, `durationMs`                  |
| `persistent_exited` | `task`, `code`                                 |
| `config_reloaded`   | `added`, `removed`, `changed`                  |
| `summary`           | `counts` by result, `results`                  |

`result` is one of `ran`, `restored`, `stat-skip`, `hash-skip`, `no-op`,
`failed`, `blocked` (a dependency failed), `cancelled`, `started` and `exited`
(persistent tasks). A shape only gains fields; a breaking change bumps `@1`.

## Errors and exit codes

An error is a line on stderr, or in JSON mode a document on stdout:

```json
{
    "schema": "ravel/error@1",
    "error": {
        "code": "task.not_found",
        "message": "no task \"biuld\" in ravel.json",
        "suggestion": "did you mean \"build\"?",
        "exit": 2
    }
}
```

| Exit | Meaning                | Codes                                                                                                                                                           |
| ---- | ---------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0    | success                |                                                                                                                                                                 |
| 1    | a task failed          | `task.failed` (names the task and its log)                                                                                                                      |
| 2    | usage or configuration | `usage.invalid`, `config.*` (`syntax`, `unknown_key`, `duplicate_key`, `invalid`, `not_found`), `workspace.invalid`, `task.not_found`, `task.cycle`, `filter.*` |
| 3    | lock or environment    | `lock.unavailable`, `environment.invalid`, `watch.already_running`, `watch.not_running`, `cache.invalid`, `internal.error`                                      |
| 130  | stopped by SIGINT      | `run.interrupted`                                                                                                                                               |
| 143  | stopped by SIGTERM     | `run.interrupted`                                                                                                                                               |
