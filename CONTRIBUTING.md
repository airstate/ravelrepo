# Contributing

Thanks for helping. Issues and pull requests are welcome at
[airstate/ravelrepo](https://github.com/airstate/ravelrepo).

## Before you open a pull request

- `gofmt -l cmd internal` prints nothing, `go vet ./...` is clean, and
  `go test -race ./...` passes on macOS **and** Linux. If you have only one,
  CI runs the other; say which one you ran.
- A new behaviour has a test. A test that guards a rule must fail without the
  rule: break the rule once and watch the test go red.
- A change to the config structs regenerates the schema:
  `go test ./internal/config -update-schema`.
- A user-facing change has an entry under "Unreleased" in
  [CHANGELOG.md](CHANGELOG.md) and an update in `docs/`.
- After a dependency change, run `go mod tidy`.

[docs/development.md](docs/development.md) has the package layout and the test
tiers.

## Rules the code relies on

These are easy to break and hard to notice. A change that touches one needs a
test that proves it still holds.

- **Graph-only reruns.** A watch runs and restarts only nodes of the graph its
  filters selected. A dependent outside the graph never starts, even when its
  dependency rebuilds.
- **A group is stopped as a group.** Every task runs in its own process group.
  A stop is SIGINT to `-pgid`, SIGKILL after `stopGraceMs`, then a wait until
  no member runs. A restart starts the new process only once the old group is
  empty, so it never meets `EADDRINUSE`.
- **Linux: every child is spawned from one locked OS thread**, because
  `Pdeathsig` fires when the parent _thread_ exits.
- **The marker clock.** "Started at" is the mtime of a file ravel writes, not
  `time.Now()`: a host and a container can disagree about the time.
- **Owner records before outputs.** A run or restore writes the output root's
  owner record first, so a crash leaves no valid stamp rather than a wrong one.
- **ctime counts.** `tar -x`, `rsync -a` and `cp -p` restore old mtimes onto
  new content; ctime cannot be set from user space.
- **Outputs are never inputs.** Writing a task's outputs never retriggers a
  watch.
- **No timing assertions on real backends.** Exact counts only with the fake
  file-watch backend and the fake clock; real backends assert "eventually".

## Conventions

- Every command prints human text or JSON; JSON mode writes only JSON to
  stdout. A new command gets both, and a case in `internal/cli/cli_test.go`.
- Errors are `diag.Error` values with a stable code and, where one exists, a
  suggestion that names the fix.
- A JSON shape only gains fields. A breaking change bumps its `@1` version.

## License

By contributing, you agree that your contributions are licensed under the
[MIT License](LICENSE).
