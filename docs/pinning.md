# Pinning a version for a team

A repo that runs its tasks through ravel should pin one ravel version, so every
developer and CI job decides "up to date" the same way.

## With npm (simplest)

Add the package with an exact version at the workspace root:

```json
{"devDependencies": {"ravelrepo": "0.1.1"}}
```

`pnpm install` puts `rav` and `ravel` in `node_modules/.bin`, and the lockfile
pins the binary's hash. CI and Docker images need no Go. To upgrade, change the
version and install.

## With Go: a shim

Without npm, Go's `go install …@version` installs an exact release, and a small
shim in your repo makes that automatic.

### The shim

Copy [examples/ravel.sh](../examples/ravel.sh) into your repo, for example as
`tools/ravel.sh`, and set `version` at its top. On each call it:

1. finds Go (also at `/usr/local/go/bin` when a login shell reset `PATH`);
2. looks for the binary at `<cache>/bin/<version>-<os>-<arch>/ravel`, where
   `<cache>` is `RAVEL_CACHE_DIR`, else the main checkout's `.ravel-cache`, so
   the main checkout and all its worktrees share one install;
3. installs that version with `go install` when the binary is missing, using
   cgo only on macOS (FSEvents);
4. runs the binary with the same arguments.

The first call prints `ravel: installing … (once per version)`. Later calls add
only the cost of a shell start.

### Wiring the shim into pnpm

Make the shim a workspace package's `bin`, so `pnpm rav` and
`node_modules/.bin/rav` work after `pnpm install`:

```json
{
    "name": "@acme/ravel",
    "private": true,
    "bin": {"ravel": "bin/ravel.sh", "rav": "bin/ravel.sh"},
    "ravel": {"internal": true}
}
```

Add it to the root `package.json` as `"@acme/ravel": "workspace:*"`. The
`"ravel": {"internal": true}` key hides this package from ravel's own task
graph.

The shim never runs from a pnpm lifecycle script, so `pnpm install` in a Docker
image or a CI job needs no Go. Only a call to `rav` does.

### CI

Install Go before the first `rav` call, and cache Go's module and build caches
with the shim as the key, so a version change rebuilds once:

```yaml
- uses: actions/setup-go@v5
  with:
      go-version: '1.27'
      cache-dependency-path: tools/ravel.sh
- run: pnpm rav run build test
```

## Containers

In a dev container that mounts only a worktree, git cannot find the main
checkout, so the shim would install into the worktree. Set `RAVEL_CACHE_DIR` to
a path every checkout mounts, such as `/src/.ravel-cache`, so one install and
one output cache serve them all. Run the container with an init process
(`init: true` in compose), because ravel as PID 1 must reap orphaned processes.

## Upgrading

1. Read the [changelog](../CHANGELOG.md) for the new version.
2. Change the version in `package.json`, or `version` in the shim.
3. Run `rav --version` once to install it, then your usual tasks.

A new version may change how task hashes are computed. The first run after an
upgrade can then rebuild tasks that were up to date. That is expected and
happens once.
