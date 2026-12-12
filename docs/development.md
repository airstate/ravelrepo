# Working on ravel

```sh
gofmt -l cmd internal && go vet ./... && go test -race ./...   # on a macOS host
docker run --rm -v "$PWD":/src -w /src golang:1.27-bookworm \
    sh -c 'go vet ./... && go test -race ./...'                # in Linux
```

Both must pass: macOS is FSEvents with no `Pdeathsig`; the container is Linux,
and on Docker Desktop it also covers a bind mount with synthesized inotify
events. CI ([.github/workflows/ci.yml](../.github/workflows/ci.yml)) runs raw
Linux, raw macOS and a `golang` container, and checks `gofmt` and that `go.mod`
and `go.sum` are tidy. ravel needs Go 1.26 or newer.

To try a change on a real workspace, build it and call it by path:

```sh
go build -o /tmp/ravel ./cmd/ravel && (cd ~/your-workspace && /tmp/ravel run build)
```

## Layout

| Package                  | Holds                                                                |
| ------------------------ | -------------------------------------------------------------------- |
| `cmd/ravel`              | `main`                                                               |
| `internal/cli`           | one file per command; output mode, cache directory, signals          |
| `internal/output`        | human and JSON rendering, styles, turbo-style prefixes               |
| `internal/diag`          | error codes, exit codes, suggestions                                 |
| `internal/config`        | `ravel.json` parsing (hujson), validation, the JSON Schema           |
| `internal/workspace`     | the pnpm workspace: packages, dependencies, scripts                  |
| `internal/filter`        | selectors and filter sets                                            |
| `internal/graph`         | task expansion, no-op nodes, cycles, order, closures                 |
| `internal/inputs`        | the walk: ignore rules, globs, symlinks, nested checkouts            |
| `internal/hashing`       | the memo, file and task hashes, env and fingerprints                 |
| `internal/state`         | `.ravel/<env>/`: stamps, owners, why records, logs, the marker clock |
| `internal/lock`          | `flock` helpers, atomic writes                                       |
| `internal/freshness`     | the up-to-date decision, as pure functions over facts                |
| `internal/cache`         | store, restore, integrity, eviction                                  |
| `internal/runner`        | `rav run`: scheduling, locks, execution, persistent tasks in `run`   |
| `internal/supervisor`    | process groups, the stop, the `Pdeathsig` spawner                    |
| `internal/groups`        | the record of live groups, for `rav clean`                           |
| `internal/watch`         | the watch engine: cycles, servers, reload, the control socket        |
| `internal/watch/backend` | inotify (Linux), FSEvents (macOS), a fake                            |
| `internal/fixture`       | throwaway workspaces for tests                                       |
| `internal/e2e`           | the real binary against sh-only workspaces; the benchmark            |

## Tests

- Unit tests sit beside their code. The watch engine's tests use the fake
  backend and a fake clock, so they may count exactly. Tests on a real backend
  assert "eventually", with generous timeouts, and never a duration.
- `internal/e2e` builds `rav` and drives it as a subprocess with the real
  watcher: both skip paths, the shared cache across two checkouts, every row of
  the `rerunDependencies` × `restart` matrix, SIGTERM, and `kill -9`.
- `go test -run XXX -bench . ./internal/e2e/` runs the 10,000-file benchmark.
- `ravel.schema.json` is generated from the config structs; a test fails when
  they drift (`go test ./internal/config -update-schema` rewrites it).
- A test that guards a rule must fail without it: break the rule once and watch
  the test go red before you commit.

## Releases

A release is a `vX.Y.Z` tag on `main`. Pushing it runs
[release.yml](../.github/workflows/release.yml), which builds the four binaries
on macOS (`scripts/build-npm.sh`), attaches them to a GitHub release, and
publishes the npm packages (`scripts/publish-npm.sh`): `@ravelrepo/<os>-<arch>`
with one binary each, then `ravelrepo`, whose launcher `exec`s the binary of
the installed platform package. `go install …@vX.Y.Z` works from the tag
through the Go module proxy.

To publish by hand from a Mac: `sh scripts/build-npm.sh vX.Y.Z && sh
scripts/publish-npm.sh`. Published versions are skipped, so either path can
run after the other. Before tagging, move the entries under
"Unreleased" in [CHANGELOG.md](../CHANGELOG.md) to the new version. A change
to the hash inputs, the state layout or the cache format is called out there,
because it makes the first run after an upgrade rebuild.

## Dependencies

Well-known libraries over hand-written code: cobra with charm's fang (CLI),
lipgloss (styles, tables), hujson (JSONC), invopop/jsonschema, yaml.v3,
dominikbraun/graph, doublestar (globs), go-git's gitignore, zeebo/xxh3,
klauspost/compress (zstd), renameio (atomic writes), gofrs/flock, x/sync,
fsnotify and fsnotify/fsevents, gopsutil (process start times), clockwork (fake
clock), levenshtein (suggestions), testify. Modules download into Go's module cache on a
first build and are verified against `go.sum`.
