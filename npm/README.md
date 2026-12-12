# ravelrepo

[ravel](https://github.com/airstate/ravelrepo) is a task runner for pnpm
workspaces. It runs the `package.json` scripts of your packages in dependency
order, skips the tasks whose inputs did not change, shares built outputs
between a checkout and its git worktrees, and supervises dev servers. It only
ever runs the tasks in the graph you selected.

```sh
pnpm add -D -w ravelrepo
pnpm rav run build --filter=@acme/api...
```

The package ships prebuilt binaries for macOS and Linux (x64 and arm64) and
runs no install script. `ravel` and `rav` are the same command.

Documentation: [README](https://github.com/airstate/ravelrepo#readme),
[getting started](https://github.com/airstate/ravelrepo/blob/main/docs/getting-started.md),
[ravel.json](https://github.com/airstate/ravelrepo/blob/main/docs/config.md),
[coming from Turborepo](https://github.com/airstate/ravelrepo/blob/main/docs/migrating-from-turbo.md).

MIT licensed.
