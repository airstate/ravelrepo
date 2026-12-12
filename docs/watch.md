# Watch

```sh
rav watch dev --filter=@acme/api... --filter=@acme/web
```

1. ravel builds the task graph for the filters, as `run` would.
2. It runs every non-persistent task in the graph once, then starts the
   persistent tasks whose dependencies succeeded.
3. It reacts to file changes until SIGINT or SIGTERM, which stop every task's
   process group in parallel (exit 130 or 143).

**Only the graph runs.** ravel watches the packages of the graph's nodes and
re-runs and restarts only those nodes. A package that depends on a rebuilt one
but is not in the graph never starts. This is why ravel exists: `turbo watch dev --filter=api...` also started
`admin#dev`, a dependent of `api` outside the filter, after every edit to
`api`, and never stopped it, so the next start failed with `EADDRINUSE`. The
end-to-end suite checks that this cannot happen.

## A cycle

Changes are collected until `watch.debounceMs` (default 200) passes with no
new one; then one cycle runs. Changes during a cycle wait for the next one.

1. An event's path is matched against its package's tasks' `inputs` (outputs
   and ignored paths drop out). Matching non-persistent tasks are dirty, as is
   every task in the graph that depends on them, but only where some
   persistent task with `rerunDependencies: true` needs them.
2. `stop-first` servers whose dependencies are dirty stop now.
3. The dirty tasks run through the hash path ([up-to-date.md](up-to-date.md)).
4. Each persistent task restarts at most once, per the
   [matrix](config.md#rerundependencies--restart): when a dependency's hash
   changed (row 1), or when its own input changed (row 4). A `touch`, or an edit
   outside every input such as a `_test.go` file, changes no hash and restarts
   nothing.

A restart starts the new process only once the old group is empty, so a server
never meets its predecessor's port.

**Failures:** a failed task blocks its dependents for the cycle. With `swap`
the old server keeps running; with `stop-first` it stays stopped until a cycle
succeeds. The task's line names its log.

**A server that exits on its own** is reported and not restarted in a loop. A
`restart` mode server starts again on its next restart; any server starts again
with `rav restart`.

**New directories** get a watch at once and are scanned, so files written
before the watch existed count. **Config changes** (`ravel.json`,
`pnpm-workspace.yaml`, any `package.json`) are validated; an invalid one is
reported and the old config kept. A valid one is applied in process: tasks that
were removed or whose definition changed stop, new ones start, and unchanged
ones keep running, so `next dev` keeps its state through a `package.json` edit.

## Status and restart

The watch serves a Unix socket at `/tmp/ravel-<uid>/<hash>.sock`, the hash of
the checkout and the environment, so its length is fixed (macOS limits socket
paths to 104 bytes) and it stays off the bind mount. `rav status` and
`rav restart` talk to it, and must run where the watch runs. When the watch runs in
a container, run them there too (`docker compose exec dev rav status`). One watch runs
per checkout and environment; a second one refuses to start.

## Processes

Each task is its own process group, started with stdin from `/dev/null`. A stop
sends SIGINT to the group, then SIGKILL after `stopGraceMs`, and waits until no
member runs. Shell background jobs ignore SIGINT, which is why SIGKILL follows.

- **Linux:** each group leader gets `Pdeathsig: SIGKILL`, so a `kill -9` of
  ravel takes the leaders down. Grandchildren are not covered. When ravel is
  PID 1 (a container without an init), orphans of a task's group become ravel's
  children; ravel reaps their zombies, and a group of zombies counts as empty.
  Compose still sets `init: true`, and ravel warns when it runs as PID 1.
- **macOS:** no `Pdeathsig`. Each live group is recorded with its leader's and
  ravel's start times (`.ravel/<env>/groups/`). A later `rav run` or
  `rav watch` warns about groups whose ravel has gone, and `rav clean` stops
  them; groups of a live ravel are never touched.

## Backends and cost

- **Linux:** inotify (`fsnotify`), one watch per directory, never per file. On a
  Docker Desktop bind mount the events are synthesized: an atomic save arrives
  as delete and create, there are no move events, and a new directory's event
  lacks the directory bit. ravel therefore treats every event as "this path
  changed" and reads facts with `lstat`. A queue overflow marks every task dirty
  and runs one cycle.
- **macOS:** FSEvents (`fsnotify/fsevents`), one stream per watched root with
  file-level events, filtered in Go. Paths are resolved through symlinks first
  (`/var` is `/private/var`).
- **Idle:** ravel blocks on the backend. No timer fires while nothing changes,
  and no file index lives in memory; file facts live in the memo on disk. The
  heap a cycle used goes back to the OS after it. Measured on a
  two-server workspace (247 inotify watches): no CPU time in 60 idle seconds,
  17 MB resident, 21 MB after two edit cycles.
