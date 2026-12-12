# Filters

`--filter=<selector>` (or `-F`), repeatable, turbo's syntax:

| Selector      | Selects                                                             |
| ------------- | ------------------------------------------------------------------- |
| `pkg`         | that package (`@acme/api`; globs work: `@acme/web-*`)               |
| `pkg...`      | the package and every workspace package it depends on, transitively |
| `...pkg`      | the package and every package that depends on it, transitively      |
| `./path/glob` | packages whose directory matches (`./apps/*`)                       |
| `!<selector>` | excludes what the selector matches                                  |

The selection is the union of every positive filter, or **every package** when
there is none; exclusions apply after. So `rav run test
--filter=!@acme/e2e` tests every package but one.

A filter selects packages, and the task graph then adds what the tasks depend on.
`rav run build --filter=@acme/api` builds `@acme/api`'s dependencies too,
because `build` depends on `^build`; only `@acme/api`'s own `build` is requested.

A package name that matches nothing is an error with a suggestion
(`filter.no_match`). A glob or path that matches nothing is not. ravel never
infers a filter from the current directory.
