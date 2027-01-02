# Configuration

`.golyze.yaml` says which rules are on, at which level, with which options and for which files. [`golyze init`](cli-init.md) writes a first one. [`golyze baseline update`](cli-baseline-update.md) then [records](#old-findings) the findings that the code already has.

Each file uses the nearest `.golyze.yaml`, in its directory or above it. A [target through a symbolic link](cli-run.md#targets) to a directory of the repository has the one of that directory. Where the path goes through another link, such as one that leads into the repository or out of it, a `.golyze.yaml` above the path as written wins, and without one, golyze looks above the directory that the link leads to. A file without one gets `golyze:recommended`. [Presets](#presets) says what is in it.

```yaml
extends:
  - golyze:recommended

rules:
  staticcheck/ST1003: warning
  govet/shadow: { level: warning, options: { ignore-names: [err] } }
  local/clock: error

overrides:
  - files: ["**/*_test.go"]
    rules:
      govet/shadow: off

ignores:
  - "internal/gen/**"

builds:
  default: { tags: [integration] }
```

The name has to be `.golyze.yaml`. golyze says so about a `golyze.yaml`, `golyze.yml` or `.golyze.yml` that it does not read. Up to v0.0.7 the name was `golyze.yaml`: rename the file, and [install the skill for agents](cli-skill.md#install-the-skill) again with `--force`, since the one from that time names the old file. A file that turns on no rule, such as one with only `ignores`, replaces the default rules by none, and `golyze run` says that too.

Unknown keys, rule IDs and options are errors, and golyze suggests the nearest rule ID, so a typo does not leave a rule off without notice. An unknown rule ID is an error at every level, `off` included, under `rules`, under `overrides` and in extended files. The options of a rule that is on in no file are not checked.

There is one exception. golyze learns the names of [Go rules](custom-rules.md#analyzers) by building them, and does not build them only to check a name. When a Go rule module is visible and no Go rule is enabled, an unknown `local/` ID set to `off` passes.

## Rules

A rule ID has the form `linter/check`: `govet/printf`, `staticcheck/SA4006`. [Rules](rules.md) has all of them, and `golyze rule list` lists those of the version you have installed. Rules under `local/` are [your own](custom-rules.md).

An upgrade of golyze can rename or remove a rule, an option or a preset. An old name is then unknown, and `golyze run` exits with code 2.

The value is a level, or a level with options, [`fix`](#fixes), [`premise`](#premises) and [`style`](custom-rules.md#style-rules):

| Level | Effect |
|---|---|
| `error` | Reported, and the run fails |
| `warning` | Reported |
| `shadow` | Recorded in the `json` output only, to try a rule out |
| `off` | Does not run |

golyze reports every finding of a line. Only a syntax error stands alone on its line, since what else is found there often only follows from it.

Options are named after the linters' own flags and settings. Two rules have one more, which lists code to leave out:

| Rule | Option | Entries | Example |
|---|---|---|---|
| `staticcheck/SA1019` | `ignore-symbols` | Deprecated symbols, or import paths for a package and every symbol in it | `google.golang.org/grpc.WithBlock`, `golang.org/x/crypto/openpgp` |
| `govet/shadow` | `ignore-names` | Names of variables | `err` |

An entry is written as the rule's message writes it, methods and fields included: `(*net/http.Transport).CancelRequest`. A package entry does not cover the packages below it.

```yaml
rules:
  staticcheck/SA1019: { level: error, options: { ignore-symbols: [google.golang.org/grpc.WithBlock] } }
  govet/shadow: { level: error, options: { ignore-names: [err, ctx] } }
```

### Fixes

[`golyze run --fix`](fixes.md) applies the fixes that are safe, and `--fix-suggestions` the others too. The fixes of these built-in rules are safe:

- `modernize`, except `atomictypes`, `importcomment`, `reflecttypeassert`, `slicesbackward`, `slicesclip` and `waitgroupgo`. A fix that `go fix` applies by default is safe, unless its rule is known to change a result, output or what `go vet` reports in code that nobody wrote to show it:
  - the fix of `atomictypes` can change what a program prints, and make `go vet` report a copied lock;
  - the fix of `waitgroupgo` can hide a call such as `t.Fatal` in a goroutine from `go vet`.

  The fix of `slicesbackward`, which `go fix` applies too, is not safe either: it changes what a loop does when its body changes the slice.

  Where golyze can tell from the code that a rewrite would change what it does, it reports nothing, also where `go fix` rewrites it;
- `golyze/unused-suppression`, which removes the rule ID, and the whole comment when it is the last one.

The fixes of other built-in rules and of [the repository's rules](custom-rules.md#offer-a-fix) are suggestions. The key `fix` changes that for a rule:

```yaml
rules:
  local/oldlog: { level: error, fix: safe }
  modernize/any: { level: error, fix: suggestion }
```

- `fix` is part of the value, as the options are: an override that gives the rule another value without `fix` returns to the rule's default.
- `fix` is an error on a built-in rule that offers no fixes, because its analyzer returns none in golyze.

### Premises

A rule of your own can declare what it depends on. It does so under `rules` only:

```yaml
rules:
  local/pooled:
    level: error
    premise:
      go: "<1.22"
      require:
        golang.org/x/sync: ">=v0.5.0 <v1.0.0" # a range
        github.com/pkg/errors: # any version
```

In a module where the premise does not hold, the rule reports nothing, and `golyze run` prints one of these lines on standard error:

```text
local/pooled is no longer needed: it applies to go <1.22, and go.mod has 1.24. Remove it from .golyze.yaml:2
local/pooled is not needed in this module: it applies to go <1.22, and api/go.mod has 1.24 (set in .golyze.yaml:2)
```

golyze reads the `require` line of the module's `go.mod`. A `replace` to another version, and a workspace that selects a newer one, are not seen. [Premises](custom-rules.md#premises) has the rest.

## Presets

golyze has two presets. Each of their rules is an `error`, and what they hold changes only in releases that raise the minor version. [Rules](rules.md) says which rule is in which.

- **`golyze:recommended`** has rules about mistakes: code that panics, hangs, loses an error, gives a wrong result or does nothing. Each was shown to be about such a mistake in a program that runs, and ordinary code that is right gets no finding from it as far as is known. Without a `.golyze.yaml`, these rules apply. Two more are about [suppression comments](#suppressions): `golyze/foreign-suppression` and `golyze/suppression-reason`.
- **`golyze:modern`** has the rules that rewrite code to a newer form of Go, such as `for i := range n`. They are the analyzers of `go fix`, without the two that `go vet` has too. golyze has them from a release of `golang.org/x/tools`, which can be newer than the one in your Go, so they can rewrite code that `go fix` leaves alone. The code they report works, so they are for a repository that wants one form everywhere.

`golyze:recommended` leaves out what `go test` and the compiler report anyway, such as `govet/printf`. For a repository whose agents do not run `go test`, turn those on by their ID.

Every other rule is off, and is turned on by its ID:

```yaml
extends:
  - golyze:recommended
  - golyze:modern

rules:
  unused/unused-object: error # unused constants, variables, functions and types
  govet/copylocks: error # often right, but the copy is often harmless
```

A few rules of `golyze:recommended`, marked "not in tests", are off in `**/*_test.go`, where code that is wrong on purpose is common. An entry for the rule under `rules` turns it on there too.

## Order

`extends` applies from top to bottom, then `rules`, then the matching `overrides`. A later value replaces an earlier one entirely, options and `fix` included: a value that gives only a level puts them back to the rule's defaults. The exceptions are [`premise`](#premises) and [`style`](custom-rules.md#style-rules): only the entry under `rules` has them, and an override does not change them.

`extends` takes the [presets](#presets) and other `.golyze.yaml` files by relative path, which starts with `./` or `../`:

```yaml
extends:
  - golyze:recommended
  - ../../.golyze.yaml
```

It takes no Go module. Several repositories [share rules and levels](custom-rules.md#share-rules-and-levels-between-repositories) through a copy of the file.

To see what applies to one file, and the file and line that set each value, run [`golyze config show <file>`](cli-config-show.md).

## Files

- **`overrides`** changes the level and the options of rules in the files its globs match. See [Options per file](#options-per-file).
- **`ignores`** drops the findings in the files its globs match. They are still type-checked. One finding is an exception, see below. A list replaces those of the files that the configuration extends, and is not added to them: repeat the globs that you want to keep, written relative to this file (see the next point). Of several files in `extends`, the list of the last one that has a list applies.
- **Globs** support `*`, `**`, `?` and `{a,b}`, and are relative to the directory of the file they are written in, also when another file extends it. `**` goes on over any number of directories. `**/` at the start or behind a `/` stands for none too, and behind other characters it does not: `gen**/*.go` matches the files below the directories whose names start with `gen`, and not `generic.go`. In a file that another one extends, only a glob that starts with `../` matches files outside its directory: `**/*.go` in `lint/base.yaml` is about the files below `lint`. When a glob without `../` matches no file there, `golyze run` names it and what to write for files elsewhere. The same holds for the file of `--config` in a subdirectory of the repository, also in a submodule. In one outside the repository, a glob that starts with `**` is about every linted file. Any other is relative to the directory of that file there too, so `api/**` in `../ci/strict.yaml` does not match the `api` of the repository: write `**/api/**`, which also matches an `api` further down, or `../repo/api/**`. `golyze run` names such a glob when the repository has files for it. `golyze baseline update` names the same globs as `golyze run`, with targets only those that a run of the same targets names. A glob that names a directory, such as `internal/gen`, `internal/gen/` or `**/gen`, matches the files below it, and `./` in front changes nothing. A glob that starts with `!` takes files out again, so it cannot be the first of a list: for every file but some, start with `"**"`. Put quotes around a glob that starts with `*` or `!`, since these mean something else in YAML; golyze says so when they are missing. One that starts with `/` is an error, and so is one with `[` or `]` (exit code 2): write `v{1,2}` instead of `v[12]`. In the name of a file or directory, `?` matches such a character, as in `api/?id?.go` for `api/[id].go`.
- **Symbolic links to a directory** are followed before a glob is matched, however golyze was started: with a link `alias` to `api`, `api/**` matches the files of both, and `alias/**` is an error. A link that leads out of the repository keeps its name. The directory of a configuration file counts as the one that it leads to, too: with a link `lint` to `tools/lint`, `../` in `lint/base.yaml` is `tools`.
- **`{a,b}` in a glob** stands for one glob for each case: `product/*/{module,client}/**` is the same as `product/*/module/**` and `product/*/client/**` in the list, and golyze names these two in what it prints. A case can hold `/`, `*` and more braces, or be empty, as in `api{,_linux}.go`. Braces without a comma or without their other half, a space beside a comma, and a glob that stands for more than 100 are errors.
- **Generated files** with the `// Code generated ... DO NOT EDIT.` header are skipped. This is about Go files: assembly files (`.s`) are checked also when they are generated, as `go vet` checks them, since the rules that report there, such as `govet/asmdecl`, look for mistakes. `ignores` leaves them out.
- **One finding can still be in a generated or ignored file:** that the package does not compile, or that golyze [did not analyze it](cli-run.md#code-that-does-not-compile). The reason is a type or syntax error, a type that does not exist, cgo, an import cycle, or what the go command refuses the package for. A syntax error is reported in whatever file it is, since it is often the cause of type errors in other files. Any other reason is there only when no other file of the package has such a finding. None is there when `ignores` matches every file of the package.
- **`builds`** sets the build tags. It maps the name of a build to its tags, as in `builds: { default: { tags: [integration, e2e] } }`, with one tag in each entry of `tags`. An entry with a space, a comma or a single quote is an error (exit code 2). `builds` can have one entry today. Several, merged into one report, are *(planned)*. A `-tags` in `GOFLAGS` replaces these tags for the run: `GOFLAGS=-tags=e2e golyze run` lints the build with `e2e` alone, and `GOFLAGS=-tags=` the build without tags. This also holds for a `-tags` set with `go env -w`. `golyze init` does not write the tags of `GOFLAGS` here. An [undefined name](cli-run.md#code-that-does-not-compile) that a tag would declare comes with the tag to set.

### Options per file

An entry under `overrides` gives a rule another level or other options in the files that its globs match. Here, shadowed variables are a `warning` in the directory `cmd` and an `error` elsewhere:

```yaml
rules:
  govet/shadow: { level: error, options: { ignore-names: [err] } }

overrides:
  - files: ["cmd/**"]
    rules:
      govet/shadow: { level: warning, options: { ignore-names: [err] } }
```

> [!IMPORTANT]
> An override replaces the whole value, so repeat the options that are to stay. With `govet/shadow: warning` there, files under `cmd` would get the default of no names, and golyze would report `err` too.

Only a [`premise`](#premises) and the mark [`style`](custom-rules.md#style-rules) stay without being repeated. To see what applies to a file, run [`golyze config show <file>`](cli-config-show.md).

A finding follows the options for the file it is in. A rule that compares files, such as `unused/unused-object`, still looks at the whole package.

A few options must be the same in every file where the rule is on, or golyze exits with code 2 and names the rule and the option:

- all options of [Go rules](custom-rules.md#analyzers), since such a rule may read them only once
- `funcs` of `govet/printf`, since what the rule finds in one package decides what it reports in others

Repeat these options in the override when you only want another level. Turning a rule `off` in an override always works.

## Several modules

A `.golyze.yaml` applies to every module below it that has none of its own, so one at the root of the repository is enough. The [record of old findings](#old-findings) is per module, in `.golyze/baseline/` next to its `go.mod`.

`golyze run` without targets lints the module that it runs in, from any directory of it, and its last line names the others. What to do with those depends on whether they are in one workspace:

- **With a `go.work` file**, one command takes several modules as targets, and applies the record of each. The target `work` is all modules of the workspace:

  ```sh
  golyze run work
  golyze baseline update work       # for example after a rule was turned on
  golyze run ./api/... ./server/... # only these modules
  ```

  `work` includes a module that is added to `go.work` later, and passes over one without Go packages, which is a usage error when a target such as `./tools/...` names it. Of a module whose files this build all leaves out, `golyze baseline` still counts the record, and `golyze run --new` and `golyze baseline update` still name [the changed files](cli-run.md#what-a-run-leaves-out). The last line of `golyze run work` names the modules that `go.work` does not use. When there is a file or directory with the name `work`, golyze takes the word for that path: name the modules instead.

  At a root without a `go.mod`, `golyze run`, `golyze baseline` and `golyze baseline update` without targets cover all modules too. `golyze rule stats`, `held` and `sample` are about one module: run them in it. `golyze rule demote` runs at the root, for the levels in its `.golyze.yaml`, and counts the judgments of all modules that take them.

- **Without one**, no single run covers several modules. Run each command in each module:

  ```sh
  golyze run
  (cd tools && golyze run)
  ```

  At the root, `golyze run` does not lint `tools`, and `golyze run ./tools/...` is a usage error. In CI, add a step for each module.

[`golyze init`](cli-init.md) at the root writes one `.golyze.yaml` for all modules below, also where the root has neither a `go.mod` nor a `go.work`, and prints the commands to run for them. In a module that a `.golyze.yaml` above applies to, it writes nothing, since another one would drop the rules of the first. To record what such a module breaks, run `golyze baseline update` in it.

## Several configurations

A directory can have a `.golyze.yaml` of its own, for the files in it and below it:

```text
.golyze.yaml                    rules for the rest of the repository
n.go
services/billing/.golyze.yaml   rules for services/billing
services/billing/main.go
```

Every run applies both, wherever it starts. `golyze run --config FILE` applies one file to everything instead.

Configurations are not merged. A nested one stands alone unless it extends the other:

```yaml
extends:
  - ../../.golyze.yaml
rules:
  local/errcheck: off
```

- **`go.mod`** has the `.golyze.yaml` nearest to it, like any file, also when the run lints only a directory below.
- **A mistake** in any configuration that applies to a linted file exits with code 2, names the file and shows no findings.
- **Rules of the repository** run only on the files of the configurations that see and enable them. Two directories can each have a rule with the same `local/` ID. See [how they run](custom-rules.md#how-they-run).
- **The options that must be the same in every file**, listed under [Options per file](#options-per-file), must be the same in all configurations of a run that turn the rule on. The options of a Go rule can differ between configurations that see different rule modules.
- **`builds`** must set the same tags in all configurations of a run. Otherwise golyze exits with code 2 and names two files that differ. Run golyze once for each. A `-tags` in `GOFLAGS` replaces the tags of them all, and golyze does not compare them. `golyze run --new`, `golyze baseline` and `golyze baseline update` need it also for a target such as `./e2e`, since they lint all of the module to compare. The error has the command.

## Editor completion

[`golyze config schema`](cli-config-schema.md) prints a JSON Schema of `.golyze.yaml` for the golyze you run. Editors that use [yaml-language-server](https://github.com/redhat-developer/yaml-language-server) then complete rule IDs, options and levels, and mark mistakes. Write it to a file:

```sh
golyze config schema > golyze.schema.json
```

and point to the file with a comment in `.golyze.yaml`. The path is relative to the `.golyze.yaml`:

```yaml
# yaml-language-server: $schema=./golyze.schema.json
extends:
  - golyze:recommended
```

The schema does not change with the repository: it accepts any `local/` ID. Run the command again after you upgrade golyze.

## Suppressions

A comment suppresses the findings of the exact rules it names, and can give the reason:

```go
//golyze:ignore local/errcheck,staticcheck/SA4017 best-effort cleanup, see #123
os.Remove(tmp)

os.Remove(tmp) //golyze:ignore local/errcheck
```

```go
//golyze:ignore-file staticcheck/ST1003 names mirror the C API in libfoo.h
package foo
```

- **Rule IDs are required**, separated by commas without spaces. No form suppresses every rule or a whole linter. What follows the first space is the reason.
- **At the end of a line**, the comment covers that line. Behind another comment on the line, it is part of that comment and an error.
- **On a line of its own**, it covers the code that starts on the next line, with all of its lines: a statement, a declaration, a struct field, a `case` clause, an argument. The blocks inside that code are left out, so a comment above a function covers its signature and not its body. In a doc comment, it covers the doc comment too.
- **`//golyze:ignore-file`** before the `package` clause covers the file.
- **For a finding on a comment that has no code below it**, such as the last comment of a block, only `//golyze:ignore-file` works.
- **In an assembly file** (`.s`) and in `go.mod`, no comment suppresses. Leave the file out with [`ignores`](#files), turn the rule `off` for it in an [override](#files), or record the finding in the [baseline](#old-findings). A `//golyze:ignore` in `go.mod` is a mistake as below.

A mistake in a comment, such as an unknown rule ID, a space after `//` or after a comma, or no code directly below, is an error of the rule `golyze/invalid-suppression`, and the comment suppresses nothing. `.golyze.yaml` cannot turn that rule off. Syntax and type errors cannot be suppressed.

Two rules check these comments:

| Rule | In `golyze:recommended` | Reports |
|---|---|---|
| `golyze/suppression-reason` | ✓ | A comment without a reason, or with one that does not match the regular expression in the option `pattern` |
| `golyze/unused-suppression` | | A rule ID that suppressed nothing while its rule is at `warning` or `error`, unless the package or one that it depends on does not type-check. A comment can still be needed under other build tags |

```yaml
rules:
  golyze/unused-suppression: warning
  golyze/suppression-reason: { level: error, options: { pattern: "#\\d+" } }
```

### Comments of other tools

What a suppression comment of another tool does depends on what reads it:

| Comment | Read by | In golyze |
|---|---|---|
| `//nolint` | golangci-lint, for the findings of all its linters | It hides nothing, and `golyze/foreign-suppression` reports it |
| `//lint:ignore` and `//lint:file-ignore` with a check of staticcheck | staticcheck | The same |
| `#nosec`, `//exhaustive:ignore`, `//revive:disable` and others | The analyzer itself, such as gosec | It hides findings of that analyzer when you have it as a [Go rule](custom-rules.md#analyzers), and nothing else. No finding: [`golyze run --new` lists it](run-messages.md#new-suppression) when a change adds it |

The rule `golyze/foreign-suppression` says which comment to write if the finding is to stay suppressed:

```console
$ golyze run
a.go:10:22: error: SA1019: os.SEEK_END has been deprecated since Go 1.7: Use io.SeekStart, io.SeekCurrent, and io.SeekEnd. (staticcheck/SA1019)
a.go:10:35: error: golyze does not honor //nolint; write //golyze:ignore staticcheck/SA1019 <reason>, and remove this comment if the repository runs no linter that reads it, such as golangci-lint (golyze/foreign-suppression)
golyze: fail: 2 errors in 1 package
```

- **The rule IDs** are those that report something where the new comment would cover it, of the linters and rules that the old one names. For a name in `//nolint`, that is also the [rule that you added](cli-rule-add.md) with the same name, whatever the case of the letters: `//nolint:noctx` names `local/noctx`. An added rule with another name is only named for a `//nolint` that lists no linters. `staticcheck/ST1000` counts too, although the old comment is what it reports, since the doc comment is then missing. The message asks for a `<reason>` where `golyze/suppression-reason` is on.
- **`it is for findings inside the code below`:** a `//nolint` above a function also covers its body in golangci-lint, and `//golyze:ignore` does not. When the linters that it names report only there, the message has the lines. Give each finding there that is to stay suppressed its own comment.
- **`this run has no error or warning that it is for`:** nothing is left to suppress, as for a linter that golyze neither has built in nor got from `golyze rule add`. The message speaks only of this run. Before you remove the comment, think of a rule that is `off` or at `shadow` and that you want to turn on, and of builds with other tags: they can still report something there.
- **`if the repository runs no linter that reads it`:** golyze does not look for other linters. When the repository still runs one, removing the comment would bring the finding back there.
- **`//lint:ignore for SA1019`:** the comment also names an analyzer, as in `//lint:ignore SA1019,nilerr`, which nilerr reads. The message is about `SA1019` alone.
- **`not every rule could run here`:** the package has a type error, for example, so golyze cannot tell whether something is left to suppress.
- **Its level** is `error` in `golyze:recommended`. With `off`, the comments still suppress nothing.
- **`//nolint:contextcheck`:** the analyzers contextcheck, errortype, ireturn and nilaway read a `//nolint` with their name too. If you have the one it names as a rule, such as `local/contextcheck`, the comment is not reported.
- **Comments that say something about the code** or ask for a check, such as `//exhaustive:enforce` and `//bodyclose:handled`, are not reported.

If the repository still runs golangci-lint or staticcheck, the option `allow` lists their comments by the first word, `nolint` or `lint`, and golyze does not report them. They suppress nothing in golyze all the same:

```yaml
rules:
  golyze/foreign-suppression: { level: error, options: { allow: [nolint] } }
```

For a single place, write `//golyze:ignore golyze/foreign-suppression` and why.

### New suppressions and weaker configuration

An agent that gets stuck on a finding can add a comment and pass, or turn the rule off. golyze does not stop that. It shows it: after the findings, [`golyze run --new`](new-findings.md) lists what the change added, and neither line fails the run:

```console
$ golyze run --new
new suppression: internal/db/client.go:42: //golyze:ignore local/errcheck best-effort cleanup
weaker: .golyze.yaml:5: local/errcheck went from error to off in internal/gen/**
golyze: pass: 0 findings in 12 packages; new since origin/main (0 existing not shown)
```

- **In a pull request,** run it in CI, so that the reviewer sees the lines.
- **For a review by a code owner,** list the files that decide what passes in `CODEOWNERS`. On GitHub, also turn on "Require review from Code Owners" for the default branch:

  ```text
  .golyze/      @your-org/lint-owners
  .golyze.yaml  @your-org/lint-owners
  ```

  The judgments of [`golyze feedback`](cli-feedback.md) need no review: a line `**/.golyze/feedback/` with no owner, after these, leaves them out.

- **An agent** asks before it does either, when it follows [the skill](cli-skill.md).

See [Suppressions in the design doc](design.md#suppressions).

### Lowering rules that are not useful

A rule about style that people keep judging as not useful should not fail runs. [`golyze rule demote`](cli-rule-demote.md) lowers such a rule to `warning` in `.golyze.yaml` and prints the numbers that speak for it:

```console
$ golyze rule demote
staticcheck/ST1005: error -> warning (9 of 31 judged findings are not useful)
  .golyze.yaml:14
```

It goes by the committed judgments of [`golyze feedback`](cli-feedback.md). `golyze run` does not read those, so nothing changes until someone merges what the command wrote. Run it in a scheduled job on the default branch:

```yaml
# .github/workflows/demote.yaml
name: demote
on:
  schedule:
    - cron: "0 4 * * 1"
  workflow_dispatch:
permissions:
  contents: write
  pull-requests: write
concurrency: demote
jobs:
  demote:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
        with:
          ref: ${{ github.event.repository.default_branch }}
          # golyze runs the Go rules of the repository, which could read it.
          persist-credentials: false
      - uses: actions/setup-go@v7
        with:
          go-version-file: go.mod
      # Install golyze here, as the job that runs `golyze run` does.
      - run: golyze rule demote | tee "$RUNNER_TEMP/demoted.txt"
        env:
          GOTOOLCHAIN: auto # for Go rules, which can need a later Go than go.mod
      - name: Open or update the pull request
        env:
          GH_TOKEN: ${{ github.token }}
        run: |
          git ls-files -z --modified -- '*.yaml' '*.yml' | xargs -0r git add --
          if git diff --cached --quiet; then exit 0; fi
          git config user.name "github-actions[bot]"
          git config user.email "41898282+github-actions[bot]@users.noreply.github.com"
          gh auth setup-git
          git switch -c golyze-demote
          git commit -m "chore: lower golyze rules that are judged not useful" -m "$(cat "$RUNNER_TEMP/demoted.txt")"
          git push --force origin golyze-demote
          # Without the pull requests of forks, whose branches can have any name.
          if [ "$(gh pr list --head golyze-demote --json isCrossRepository --jq 'map(select(.isCrossRepository | not)) | length')" = 0 ]; then
            gh pr create --head golyze-demote --fill
          fi
```

- **Who merges the pull request decides about the lower level**, with the numbers in its description, so do not merge it automatically.
- **To keep the rule at `error`**, close the pull request, and narrow the rule by the reasons that `golyze rule stats <rule>` prints, or take the [mark](custom-rules.md#style-rules) off a rule of your own. Otherwise the next run opens it again.
- **Several modules:** run the command where the `.golyze.yaml` with the levels is. It counts the judgments of [every module that shares an entry](cli-rule-demote.md). At the root of a workspace without a `go.mod`, set `go-version-file: go.work`.
- **Permissions:** the repository setting that lets GitHub Actions create pull requests must be on. A pull request opened with `github.token` starts no other workflows, so when yours needs checks to merge, use the token of a GitHub App.
- **Go rules run in this job**, and what they leave behind can reach the token of the step after them and get into the pull request. To keep the two apart, run the command in a job with `contents: read`, and give a second job the change as a patch: the `git ls-files` line above, and then `git diff --cached --binary`, and there `git apply --index --allow-empty`. Let the second job fail when `git diff --cached --quiet --no-renames -- . ':(exclude,glob)**/.golyze.yaml'` does, which finds a change to any other file. Exclude the files that `extends` names too.

## Old findings

Old findings are those that the code already has. There are two ways to keep them from failing a run:

| To check | Use |
|---|---|
| Only what a change added, while you work or [in a pull request](new-findings.md#pull-requests-in-ci) | [`golyze run --new`](new-findings.md). It needs no file in the repository |
| The whole module | A baseline, a committed record of the findings that exist. [`golyze run`](cli-run.md#with-a-baseline) then fails only on what exceeds it |

### Turn on a rule that old code breaks

New code then has to follow the rule, and the old code can stay as it is. [Adopt an analyzer](adopt-an-analyzer.md) shows the whole path of a rule, with this as one of its steps.

1. Set the rule to `error` in `.golyze.yaml`:

   ```yaml
   rules:
     local/errcheck: error
   ```

   An analyzer that golyze does not have comes in with [`golyze rule add`](custom-rules.md#use-a-published-one), which prints its ID. It proposes the level `shadow`, at which findings fail nothing, so that you can [look at them](cli-rule-sample.md) first.

2. Record the findings that are there:

   ```console
   $ golyze baseline update
   local/errcheck: 139 more
   golyze: pass: the record matches the code
   ```

3. Commit `.golyze.yaml` and `.golyze`. Without the record, `golyze run --new` still passes, and [a line](run-messages.md#this-change-makes-golyze-check-more-which-shows) says how many findings `golyze run` will fail on.

### The record

Each rule with recorded findings has one file. It counts by package directory, declaration and file, without line numbers:

```yaml
# .golyze/baseline/staticcheck/SA4006.yaml
"internal/db:(*Client).Close@client.go": 2
"internal/db [test]:TestOpen@client_test.go": 1
```

- **`[test]`** marks the external test package (`foo_test`), and `@client.go` the file of the declaration.
- **The files are at the root of the module**, also when a directory below has a `.golyze.yaml` of its own. Of a workspace, each module has its own.
- **Edits elsewhere** change nothing. Moving a function to another file, or giving its file another name, needs an update of the record.

### Keep the record up to date

[`golyze baseline update`](cli-baseline-update.md) makes the record match the code, and [`golyze baseline`](cli-baseline.md) lists what is left, for each rule or, of one rule, for each directory. The file of a rule without findings goes.

| When | What to do |
|---|---|
| A pull request turns a rule on, fixes or moves code with recorded findings, or upgrades golyze | Run `golyze baseline update` in it |
| A function was renamed or moved to another file or package, or its file was renamed | The same: until then, `golyze run` reports its findings, and `golyze run --new` [says so](run-messages.md#the-baseline-no-longer-covers) in the pull request. Both name the command |
| A pull request conflicts in the record | Run `golyze baseline update`, which [resolves the conflict](cli-baseline-update.md), and `git add` the files that it names |
| You upgrade from a golyze that wrote declarations without their files, and `golyze run` says `recorded without a file` | Run `golyze baseline update`, once for [each build](cli-baseline-update.md) that golyze checks |
| You upgrade from a golyze that had `.golyze/approvals`, and `golyze run` exits with 2 and names the old files | Delete `.golyze/approvals`, `.golyze/baseline` and `.golyze/config`, and run `golyze baseline update` |

- **An agent can run `golyze baseline update` without asking**, since it refuses a finding in code that the change wrote: that one has to be fixed, or [suppressed](#suppressions) with a reason.
- **Forgetting it after a fix** fails nothing. The entry then leaves room for another finding of the same rule in the same declaration, until the next update. `golyze run --new` reports that one all the same, unless it is [the code that was fixed](new-findings.md#reverts-of-a-fix).

See [Baseline in the design doc](design.md#baseline).
