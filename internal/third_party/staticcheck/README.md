# staticcheck

The `Run` functions of a few checks of `honnef.co/go/tools` v0.8.2 (MIT, see
LICENSE), copied and installed in place of the upstream ones. Importing this
package installs them. These checks spent most of their time in the
pattern matcher, which builds a name string for every call it looks at, or
in work done for every file or selector that only a candidate needs. Each
copy keeps the upstream logic and adds a cheaper test in front of it that
accepts every node the upstream code can report on, so the output stays the
same:

| Check | Change |
|---|---|
| S1038, QF1010, QF1012, SA1012 | the call's function name and arguments are tested before the pattern match |
| S1008 | the statements are tested before the pattern match; the comment map is built for a candidate's file only |
| QF1008 | the path that `astutil.PathEnclosingInterval` walked from the file's root for every selector comes from the inspector's cursor and the selector's own children |

`go test ./internal/third_party/staticcheck` runs the upstream test data of
each check against the copy. Update a copy by taking the upstream file
again and reapplying the lines marked `golt:`.
