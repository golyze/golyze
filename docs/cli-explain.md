# `golyze explain`

`golyze explain` says what a rule checks, which options it has, and at which level it is.

```sh
golyze explain staticcheck/SA4006   # one rule
golyze explain staticcheck          # the rules of a linter, as golyze rule list lists them
```

It takes any rule ID that can appear in a finding: built-in rules, the repository's own rules, and those of golyze itself, such as `golyze/typecheck`. It prints, leaving out what a rule does not have:

- the description, and the URL of the rule's documentation;
- for the rules of `golyze:recommended`, why the code goes wrong, with an example that is reported and one that is not;
- the options with their types and defaults;
- the level in `golyze:recommended`, whether that leaves the rule out of test files, whether the rule is in `golyze:modern`, and the level in the current directory with the line that sets it, and the `overrides` that change it for some files;
- the [premise](custom-rules.md#premises) of a rule that has one, with what the `go.mod` of the current directory's module has when it does not hold, as `config show` prints it;
- whether the rule is about style, so that [`golyze rule demote`](cli-rule-demote.md) can lower it;
- for a rule of the repository, where it is defined.

For `local`, or a name that starts with `local/`, it builds the modules of the rules and runs them first, also when none of the rules is on. This [runs code of the repository](custom-rules.md#analyzers). `--config FILE` reads another configuration, as for `golyze run`. An unknown name exits with code 2 and suggests the nearest one.

For a rule of the repository that opens files or reads the environment by itself, it names the first line that can, since `go test` fails a package for that when a [`go.vet` file](custom-rules.md#move-a-rule-to-a-govet-file) names the rule.

It describes the rule that the configuration of the current directory sees. When a [`.golyze.yaml` below it](configuration.md#several-configurations) has a rule of its own with this ID, which a run from here applies to the files there, stderr names the command that explains that one:

```console
$ golyze explain local/no_now
golyze: unknown rule "local/no_now"
golyze: configurations below have their own rule with this ID:
  (cd 'svc' && golyze explain local/no_now)
```

The exit code stays the same. With `--config`, golyze does not look below.
