# The shared cache

One cache for the main checkout and every worktree, so a fresh worktree
restores every package its branch did not change.

**Where:** `RAVEL_CACHE_DIR`, else `cache.dir` (relative to the main checkout),
else `<main checkout>/.ravel-cache`. On a host, ravel finds the main checkout
with `git rev-parse --git-common-dir`. In a container that mounts only a
worktree, git cannot reach the main checkout; set `RAVEL_CACHE_DIR` to a
shared path there. With neither,
the cache is per checkout. `rav cache path` prints it. It is separate from
`.ravel/`, so deleting one checkout's state never empties it. A version-pinning shim may keep ravel's own binary under `bin/` in the same
directory ([pinning.md](pinning.md)).

**What is shared:** tasks with `cache: true`. `cache: "local"` tasks (the Next
builds, whose `.next` holds absolute paths and is large; the Go binaries, which
Go's own cache rebuilds fast) only ever skip in their own checkout.

## Entries

`entries/<key>/` holds `outputs.tar.zst` (relative paths, modes, symlinks as
links), `log.txt` (replayed on restore, so a restored task prints what it
printed when it ran) and `meta.json` (`key`, `task`, `size`, `archiveXXH3`,
`createdAt`, `builtIn`: the checkout label, `ravelVersion`). Files and links
are stored, not empty directories.

- **Store:** built in `tmp/`, then renamed into place. Two writers of one key
  hold the same content; the loser of the rename deletes its copy.
- **Restore:** the archive's hash is checked first; a mismatch deletes the entry
  and the task runs. The archive unpacks into the checkout's `.ravel/<env>/tmp`,
  then **each file is renamed over its old copy**, and only then are old files
  that are not in the entry deleted. A reader sees the old file or the new one,
  never neither. Restored files get the current time, so `node --watch` and
  Turbopack notice them. A path with `..`, an absolute path, or a write through
  a link is refused.

## Eviction

After each `rav run`, ravel sums the entries' `meta.json` sizes (no running index: a
host and a container can share the directory, and `flock` does not cross that
boundary). Over `cache.maxSizeMB`, it deletes the least recently used entries;
a restore touches `meta.json`. Deletion renames into `trash/` first, so a reader
holding an open file keeps it. Staging directories older than an hour in
`tmp/`, left by a store that was killed, are deleted too.

```sh
rav cache path     # the directory, entry count and size
rav cache prune    # evict down to cache.maxSizeMB now
rav cache clear    # delete every entry
```

A removed worktree leaves only its entries behind, and eviction ages them out.
