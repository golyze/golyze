# `golyze rule held`

`golyze rule held` lists the findings of a rule that `golyze run` holds back, and why.

A rule without a finding in `golyze run` can still find something, which comes back where golyze does not run the rule, such as in `go test` with a [`go.vet` file](custom-rules.md#move-a-rule-to-a-govet-file). This lists it.

```console
$ golyze rule held local/errcheck
db/migrate/run.go:31:2: unchecked error
    off: .golyze.yaml:9 (overrides: db/migrate/**)
store/close.go:18:9: unchecked error
    comment at line 17: the file is only read

golyze holds back 2 findings of local/errcheck
options, which only golyze applies: exclude (.golyze.yaml:5)
```

It lints the module and lists each finding that a `//golyze:ignore` comment, a level in `overrides`, a glob in `ignores` or a generated file keeps out of `golyze run`, with every reason that it has. With none, it says so, and exits with 0 in both cases. It exits with 2 for a rule that is off for every file or that golyze does not have, a rule about golyze's comments or configuration, wrong usage, and code that cannot be analyzed.

- **Not held back** are findings that `golyze run` reports, that the baseline has or that the rule has at `shadow` everywhere. It only counts them.
- **Options** that `.golyze.yaml` sets are named with their lines. What an option leaves out, golyze cannot tell. Options that [must be the same in every file](configuration.md#options-per-file) also apply where the rule is off.
- **For a rule that can open files by itself**, it names the line, as [`golyze explain`](cli-explain.md) does. The rule may still [move to a `go.vet` file](custom-rules.md#move-a-rule-to-a-govet-file): golyze cannot tell whether a run reaches the line.
- **Where golyze never runs the rule**, it cannot tell what comes back, and prints a line instead:
  - directories whose configuration does not have the rule, such as `not run in api: api/.golyze.yaml does not have it`;
  - files that the build leaves out, also where that is every file of a directory. The run takes the tags of [`builds`](configuration.md#files) and of `GOFLAGS`;
  - the module, when the [premise](custom-rules.md#premises) of the rule does not hold there.
- **`--config FILE`** uses this configuration for every file, as `golyze run` does.
