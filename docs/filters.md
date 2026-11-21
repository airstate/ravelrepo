# Filters

`--filter=<selector>` (or `-F`), repeatable, turbo's syntax:

| Selector      | Selects                                                                        |
| ------------- | ------------------------------------------------------------------------------ |
| `pkg`         | that package (`@social-square/core`; globs work: `@social-square/companion-*`) |
| `pkg...`      | the package and every workspace package it depends on, transitively            |
| `...pkg`      | the package and every package that depends on it, transitively                 |
| `./path/glob` | packages whose directory matches (`./quick/apps/*`)                            |
| `!<selector>` | excludes what the selector matches                                             |

The selection is the union of every positive filter, or **every package** when
there is none; exclusions apply after. So `rav run test
--filter=!@social-square/db-tests` tests every package but one.

A filter selects packages, and the task graph then adds what the tasks depend on.
`rav run build --filter=@social-square/core` builds core's dependencies too,
because `build` depends on `^build`; only core's own `build` is requested.

A package name that matches nothing is an error with a suggestion
(`filter.no_match`). A glob or path that matches nothing is not. ravel never
infers a filter from the current directory.
