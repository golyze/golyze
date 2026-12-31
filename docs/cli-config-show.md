# `golyze config show`

`golyze config show` prints the configuration in effect for a file, and where each value comes from.

```console
$ golyze config show internal/db/client_test.go
configuration: .golyze.yaml

local/errcheck              off      .golyze.yaml:9 (overrides: **/*_test.go)
govet/shadow                error    lint/base.yaml:2 (extends)
    ignore-names: [err]
golyze/invalid-suppression  error    always on
local/no_time_now           warning  .golyze.yaml:5
    defined in .golyze/rules
staticcheck/SA5007          error    golyze:recommended
```

It prints the rules in effect for one Go file, assembly file or `go.mod`, from the `.golyze.yaml` nearest to the file. `--config FILE` shows another configuration, as for `golyze run`. Under each rule are:

- the options that differ from the default, each followed by its own place when another entry than the level's sets it;
- `fix`, where the rule's entry sets it;
- the [premise](custom-rules.md#premises) of a rule that has one, with what the `go.mod` of the file's module has when it does not hold.

A place is the line of the rule's entry, or the name of a preset. Rules that are off are listed only when a file or an override turned them off, or `golyze:recommended` leaves them out of test files.

For a file that `golyze run` does not lint even when named, it says why instead, such as a glob in `ignores` or a build constraint. A file under a directory that `./...` skips, such as `testdata` or one that `go.mod` ignores, gets a note and its rules.

For an assembly file (`.s`), it lists only the rules that can report there: `govet/asmdecl`, `govet/buildtag`, `govet/directive`, `govet/framepointer` and the Go rules of the repository.

For a `go.mod`, it lists only the rules that can report there: the [Go rules](custom-rules.md#analyzers) of the repository. A note says that a run reports on `go.mod` when it lints a package of the module, not when it names only files. A `go.mod` that `ignores` matches gets the reason instead.

It exits 0, or 2 for a file that does not exist, a mistake in the configuration, or a package that go cannot list. The findings in the code play no role. With Go rules enabled, it builds and runs them first, as `golyze run` does, so it runs code from the repository.
