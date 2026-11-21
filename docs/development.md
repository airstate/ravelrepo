# Working on ravel

```sh
cd tools/ravel
gofmt -l cmd internal && go vet ./... && go test -race ./...   # on the macOS host
docker compose run --rm --no-deps -e GOWORK=off mono \
    sh -c 'cd tools/ravel && go vet ./... && go test -race ./...'   # in Linux
```

Both must pass: the macOS host is raw macOS (FSEvents, no `Pdeathsig`), the
container is Linux on a Docker Desktop bind mount. CI (`.github/workflows/ravel.yml`)
adds raw Linux and a `golang` container, and checks `gofmt` and that `go.mod`
and `go.sum` are tidy. ravel needs Go 1.26 or newer; the mono image ships 1.27.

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

On the real repo, `scripts/repro-watch-leak.sh ravel` starts `rav watch dev
--filter=@social-square/core...` in the mono container, edits core from the
host twice, and prints a PASS or FAIL line per check.

## The shim

`bin/ravel.sh` is every `package.json` bin's target. It hashes the Go sources
(not tests), `go.mod`, `go.sum`, `go env GOVERSION` and
`uname -sm` with `cksum`, and runs `<cache>/bin/<key>/ravel`, building it first
when it is missing (`-mod=readonly -trimpath -buildvcs=false`, `GOWORK=off`,
cgo only on macOS). Concurrent first runs each build and rename into place; the
copies are identical. It never builds from a pnpm lifecycle script, so Docker
and CI installs need no Go. A call costs about 75 ms on the host and 20 ms in
the container once built.

## Dependencies

Well-known libraries over hand-written code: cobra with charm's fang (CLI),
lipgloss (styles, tables), hujson (JSONC), invopop/jsonschema, yaml.v3,
dominikbraun/graph, doublestar (globs), go-git's gitignore, zeebo/xxh3,
klauspost/compress (zstd), renameio (atomic writes), gofrs/flock, x/sync,
fsnotify and fsnotify/fsevents, gopsutil (process start times), clockwork (fake
clock), levenshtein (suggestions), testify. Modules download into Go's module cache on a
first build and are verified against `go.sum`.
