# staticcheck

The `Run` functions of a few checks of `honnef.co/go/tools` (MIT, see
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

The checks on staticcheck's IR share more changes, which keep the IR
and the reports the same:

| Package | Change |
|---|---|
| `buildir` | the IR of an imported package holds only the objects the package refers to, where upstream creates a member for every object in the import's scope and every method of its named types; a function in a generated file, whose diagnostics golyze drops, gets its parameters only, unless the nilness or purity facts read its body, or SA2002 or SA5012 may report a call of it for what the body does; a function that is analyzed apart from its package (`internal/driver/ondemand.go`) finds the rest of the package without bodies; when each check of the run that reads the IR has said which functions it can report in (`needs.go`), the others get their parameters only too |
| `callcheck` and the 24 checks on it | one pass over the IR finds the call sites whose callee a rule names, where each upstream check walked every instruction and built the name of every callee; the sites run in the upstream order |
| SA1015, SA1025, SA2003, SA4012, SA5005, SA9007, ST1005 | the same pass gives the functions that call the function the check looks for, and the check walks only those, where upstream walked every function |

The version, and the files that differ from upstream, are in
[copies.yaml](../../upstream/copies.yaml).

`go test ./internal/third_party/staticcheck` runs the upstream test data of
each copy and of every check on the IR; `go test ./internal/third_party/staticcheck/buildir`
compares the facts of a generated file with and without its bodies.
`TestSkippedBodies` compares what the checks find, over the upstream test data
of every check and `testdata/needs`. It fails when a check finds something else
in the rest of a package after every second declaration of it moved to a
generated file, and when a check with a condition in `needs.go` finds something
in a function that the condition leaves out. Update a copy by taking the
upstream file again and reapplying the lines marked `golyze:`.
