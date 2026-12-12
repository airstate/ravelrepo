# Changelog

All notable changes to ravel. Versions follow [Semantic Versioning](https://semver.org);
before 1.0, a minor version may break configuration or state.

## Unreleased

## v0.1.2 — 2026-12-12

- The first release published from CI, with npm provenance through trusted
  publishing. The binaries do not change from v0.1.1.
- CI actions run on Node 24 (`checkout`, `setup-go`, `setup-node` v7).

## v0.1.1 — 2026-12-12

- npm: `ravelrepo` with prebuilt binaries for macOS and Linux (x64, arm64) in
  `@ravelrepo/<os>-<arch>`. No Go and no install script needed.
- GitHub releases carry the binaries as `.tar.gz` with SHA-256 sums.

## v0.1.0 — 2026-12-12

The first public release.

- `rav run`, `watch`, `status`, `restart`, `why`, `graph`, `ls`, `cache`,
  `clean` and `completion`, with human and JSON output.
- `ravel.json`: Turborepo-style tasks, plus `restart`, `rerunDependencies`,
  `stopGraceMs`, `fingerprint`, `cache: "local"` and `trustModificationTimes`.
- Turbo filter syntax: `pkg`, `pkg...`, `...pkg`, `./path/glob`, `!`.
- The stat and hash skip paths, and a shared output cache for a checkout and
  its git worktrees.
- Watch backends: inotify (Linux) and FSEvents (macOS).
- `cmd/rav`: the short name, installed by `go install …/cmd/...`.
- Module path `github.com/airstate/ravelrepo`.
