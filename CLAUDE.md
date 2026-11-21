# ravel

The repo's task runner. Users' docs: [README.md](README.md) and [docs/](docs/).
How to work on it: [docs/development.md](docs/development.md).

## What not to break

- **Graph-only reruns.** A watch runs and restarts only nodes of the graph its
  filters selected. A dependent outside the graph never starts, even when its
  dependency rebuilds. This is the bug ravel exists to fix
  (`scripts/repro-watch-leak.sh`).
- **A group is stopped as a group.** Every task runs in its own process group.
  A stop is SIGINT to `-pgid`, SIGKILL after `stopGraceMs`, then a wait until
  no member runs. The leader is reaped first (a zombie leader stays in its
  group); zombies ravel inherited as PID 1 are reaped by PID. A restart starts
  the new process only once the old group is empty, so it never meets
  `EADDRINUSE` from its predecessor.
- **Linux: every child is spawned from one locked OS thread** (`Pdeathsig`
  fires when the parent *thread* exits).
- **The marker clock.** "Started at" is the mtime of a file ravel writes, not
  `time.Now()`: host edits through virtiofs and the container's clock can
  disagree.
- **Owner records before outputs.** A run or restore writes the output root's
  owner record first, so a crash leaves no valid stamp rather than a wrong one.
- **ctime counts.** `tar -x`, `rsync -a` and `cp -p` restore old mtimes onto
  new content; ctime cannot be set from user space.
- **Outputs are never inputs.** A task's declared outputs are excluded from its
  inputs, so writing them never re-triggers a watch.
- **No timing assertions on real backends.** Exact counts only with the fake
  backend and the fake clock; real backends assert "eventually".

## Conventions

- Go, following search-engine's conventions. `gofmt`, `go vet`, and
  `go test -race ./...` pass on the macOS host and in the mono container.
- Dependencies are vendored. After changing `go.mod`, run `go mod vendor`;
  CI checks that `vendor/` is current.
- Every command prints human text or JSON; JSON mode writes only JSON to
  stdout. A new command gets both, and a case in `internal/cli/cli_test.go`.
- Errors are `diag.Error` with a stable code and, where one exists, a
  suggestion that names the fix.
