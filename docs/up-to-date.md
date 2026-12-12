# Up to date

For a task with `cache` not `false`, ravel decides in this order and stops at
the first answer. `rav why <pkg#task>` prints the answer and its cause.

1. **Outputs present.** Each positive output glob must match at least one file
   (`outputs: []` passes). If one matches nothing, skip to step 3: a missing
   output may still be restored, but never skipped.
2. **Stat path** (`stat-skip`). Skip if all hold:
    - the task's stamp exists, and the owner record of each output root names
      this task and the stamp's hash;
    - no input has `max(mtime, ctime)` newer than the stamp's start time;
    - the sorted list of input paths hashes to the stamp's paths digest (an
      added or deleted input changes it);
    - every dependency's current hash equals the one in the stamp, and none is
      `cache: false`.
    - everything else the task hash holds is unchanged: the definition, the
      script, the `env` values, the `fingerprint` outputs and the workspace
      digest. The stamp records each one's digest, and `rav why` names the
      one that changed ("its env changed").

    A task a watch event marked dirty skips this step: a host edit can reach the
    container before its new mtime does.

3. **Hash path** (`hash-skip`). Compute the task hash. Equal to the stamp's,
   with outputs present and owners matching: skip and refresh the stamp.
4. **Shared cache** (`restored`, `cache: true` only). An entry for the cache
   key is restored ([cache.md](cache.md)).
5. **Run** (`ran`). ravel deletes the stamp, writes the owner records, writes
   the start marker and runs the script. On success it stats the inputs again;
   if one is newer than the marker, an edit landed during the run, so it writes
   no stamp and no cache entry, and the next run decides again. On failure it
   writes nothing.

## The task hash

xxh3-128 over a canonical encoding of:

- each input's path relative to the package, and its content hash;
- the values of `env` and the output of `fingerprint`;
- the script and the task definition, without the watch-only keys
  (`rerunDependencies`, `restart`, `stopGraceMs`);
- the whole `pnpm-lock.yaml`, plus `overrides` and `patchedDependencies` from
  `pnpm-workspace.yaml`. One package's slice would miss transitive bumps;
  lockfile changes are rare enough to rebuild everything;
- the hashes of the dependency tasks. A no-op node's hash is its dependencies'.
  A `cache: false` dependency has no hash that says what it wrote, so its
  dependents always run.

Paths are relative, so the same content hashes the same in every checkout. The
**cache key** adds GOOS, GOARCH and ravel's hash-format version, since a macOS
host and a Linux container build different outputs.

## Inputs

`$DEFAULT$` is every file git would not ignore: every `.gitignore` from the repo
root down, plus `.git/info/exclude`. `node_modules` and `.git` are never
entered, nor a directory with its own `.git` entry (a nested worktree). An
explicit glob matches ignored files, but enters an ignored directory only
when its literal prefix names that directory: `.env*` at the package root
matches a gitignored `.env`, and `**/*.go` matches a gitignored
`src/local.go`, but still skips a gitignored `tmp/`. Declared outputs are
never inputs.

- **Symlinks:** a link to a file hashes its target's content. A link to a
  directory inside the repo is followed once (a visited set stops cycles). A
  link outside the repo, or a broken one, hashes the link's target string.
- **Hard links:** the memo keys on the inode, so a write-then-rename save is
  re-read. A change through another link moves the inode's ctime, which `run`
  sees. A watch cannot see it: events are per path.

## What makes it cheap

- One walk per package per invocation, shared by all its tasks, in parallel.
  Ignored directories are pruned whole.
- The stat path stops at the first newer input.
- **The memo** (`.ravel/<env>/memo/<pkg>.bin`), like git's index: a file whose
  size, mtime, ctime and inode match is not read again. An entry whose time is
  not older than the memo's own write time is "racy" and always re-read, since
  a second write in the same clock tick would leave every fact equal.
- **ctime counts:** `tar -x`, `rsync -a` and `cp -p` restore old mtimes onto new
  content, and ctime cannot be set from user space.
- **The marker clock:** every start time is the mtime of a file ravel writes,
  not the process clock. Host edits through Docker's file sharing and the
  container's clock can disagree after the Mac sleeps; the marker puts both on
  the file system's clock.

Measured on 10,000 files (`internal/e2e/bench_test.go`): a no-op run takes
29 ms on the macOS host, 20 ms in a Linux container, 57 ms on a Docker Desktop
bind mount; a `touch` of one file takes 52, 31 and 68 ms.

**Why not git's index:** git cannot open a worktree inside the container and
refuses the repo as root; its stat cache is only as fresh as the last git
command; and untracked inputs need hashing anyway.

## Shared output roots

`build` and `build:no-check` both write `dist`. Each output root has one owner
record (`owners/<pkg>/<root>.json`: task and hash), written before a run or a
restore. A stamp counts only while its owners match, so a `build` after a
`build:no-check` runs, and a crash mid-run leaves no valid stamp rather than a
wrong one. A writer locks its output roots exclusively; a task locks its
dependencies' roots shared while it runs, so an `api#test` never reads a `dist`
being rewritten. Locks are taken in sorted order and released by the kernel
when their holder dies.

## Limits

- Deleting **part** of an output (one file in `dist`) is not noticed; deleting a
  whole output root is.
- State is per environment (`.ravel/<os>-<arch>/`): host and container runs in
  one checkout keep separate stamps and do not coordinate.

## Content only

`"trustModificationTimes": false` in the root `ravel.json` turns off every
use of file times: the stat path, the memo, and the time-based part of the
post-run check. Every input is hashed on every run, and after a run every
input is hashed again and compared. It is slower (each run reads every input)
and never depends on a clock, for a file system whose times cannot be trusted.

A watch reads the paths its events named fresh in either mode: on a Docker
Desktop mount a file can, for a few ms during a burst of edits, show its old
attributes after the event that reported it.

## Forcing

`--force` runs every task without reading stamps or the cache, and still
records the result: it writes the stamp and stores the outputs in the shared
cache, so a forced rebuild refreshes the entry other checkouts restore. `--no-cache` skips the
shared cache both ways. Deleting `.ravel/` resets every stamp in the checkout,
never the shared cache.
