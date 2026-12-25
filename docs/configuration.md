# Configuration

[`golyze init`](cli.md#golyze-init) writes a first `golyze.yaml`, with the [record](#approving-new-suppressions) of what the code already has.

Each file uses the nearest `golyze.yaml`, in its directory or above it. A file without one gets `golyze:recommended`, except for the rules that need [a record](#approving-new-suppressions). [Presets](#presets) says what is in it.

```yaml
extends:
  - golyze:recommended

rules:
  staticcheck/ST1003: warning
  gocyclo/high-complexity: { level: warning, options: { min-complexity: 15 } }
  local/clock: error

overrides:
  - files: ["**/*_test.go"]
    rules:
      gocyclo/high-complexity: off

ignores:
  - "internal/gen/**"

builds:
  default: { tags: [integration] }
```

Unknown keys, rule IDs and options are errors, and golyze suggests the nearest rule ID, so a typo does not leave a rule off without notice. An unknown rule ID is an error at every level, `off` included, under `rules`, under `overrides` and in extended files. The options of a rule that is on in no file are not checked.

There is one exception. golyze learns the names of [Go rules](custom-rules.md#analyzers) by building them, and does not build them only to check a name. When a Go rule module is visible and no Go rule is enabled, an unknown `local/` ID set to `off` passes.

## Rules

A rule ID has the form `linter/check`: `govet/printf`, `staticcheck/SA4006`. [Rules](rules.md) has all of them, and `golyze rule list` lists those of the version you have installed. Rules under `local/` are [your own](custom-rules.md).

An upgrade of golyze can rename or remove a rule, an option or a preset. `golyze run` exits with code 2 then, and [`golyze migrate`](cli.md#golyze-migrate) updates your `golyze.yaml` files, suppression comments and baseline.

A linter's older golangci-lint names, `vet`, `vetshadow`, `gosimple` and `stylecheck`, are unknown in rule IDs and presets, and `golyze migrate` rewrites them too, to `govet/...` and `staticcheck/...`. `golyze migrate golangci-lint` reads them in `.golangci.yml` and `//nolint` comments.

The value is a level, or a level with options, [`fix`](#fixes), [`premise`](#premises) and [`style`](custom-rules.md#style-rules):

| Level | Effect |
|---|---|
| `error` | Reported, and the run fails |
| `warning` | Reported |
| `shadow` | Recorded in the `json` output only, to try a rule out |
| `off` | Does not run |

golyze reports one issue per line, of the highest level there. Issues at `shadow` are not part of this: they hide no other issue, and `json` has all of them.

Options have the names of golangci-lint's settings. Four rules have one more, which lists code to leave out:

| Rule | Option | Entries | Example |
|---|---|---|---|
| `staticcheck/SA1019` | `ignore-symbols` | Deprecated symbols, or import paths for a package and every symbol in it | `google.golang.org/grpc.WithBlock`, `golang.org/x/crypto/openpgp` |
| `noctx/missing-context` | `ignore-functions` | Functions and methods | `net/http.Get`, `(*net/http.Client).Get` |
| `govet/shadow` | `ignore-names` | Names of variables | `err` |
| `gosec/G115` | `ignore-conversions` | Pairs of integer types | `int -> uint32` |

An entry is written as the rule's message writes it, methods and fields included: `(*net/http.Transport).CancelRequest`. A package entry does not cover the packages below it.

```yaml
rules:
  staticcheck/SA1019: { level: error, options: { ignore-symbols: [google.golang.org/grpc.WithBlock] } }
  govet/shadow: { level: error, options: { ignore-names: [err, ctx] } }
  gosec/G115: { level: error, options: { ignore-conversions: ["int -> uint32"] } }
```

### Fixes

[`golyze run --fix`](cli.md#fixes) applies the fixes that are safe, and `--fix-suggestions` the others too. The fixes of these built-in rules are safe:

- `nlreturn`, `wsl` and `wsl_v5`, which add and remove blank lines (`wsl_v5` also groups declarations);
- `whitespace`, unless its option `multi-if` or `multi-func` is on, since its fix then deletes a comment at the end of a function;
- `modernize`, except `importcomment`, `reflecttypeassert`, `slicesbackward` and `slicesclip`. These are the fixes that `go fix` applies by default, without the one of `slicesbackward`, which changes what a loop does when its body changes the slice;
- `golyze/unused-suppression`, which removes the rule ID, and the whole comment when it is the last one.

The fixes of other built-in rules and of [Go rules](custom-rules.md#analyzers) are suggestions, and so are those of [pattern rules](custom-rules.md#fix-what-a-rule-reports) whose file does not say `fix-safety: safe`. The key `fix` changes that for a rule:

```yaml
rules:
  local/oldlog: { level: error, fix: safe }
  modernize/any: { level: error, fix: suggestion }
```

- `fix` is part of the value, as the options are: an override that gives the rule another value without `fix` returns to the rule's default.
- `fix` is an error on a rule that offers no fixes: a pattern rule without a fix, or a built-in rule whose analyzer returns none in golyze. That includes some that golangci-lint can fix, such as `misspell`, `godot`, `gocritic` and `revive`.

### Premises

A rule of your own can declare what it depends on. A pattern rule does so [in its file](custom-rules.md#premises), and a Go rule here, under `rules` only:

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
local/pooled is no longer needed: it applies to go <1.22, and go.mod has 1.24. Remove it from golyze.yaml:2
local/pooled is not needed in this module: it applies to go <1.22, and api/go.mod has 1.24 (set in golyze.yaml:2)
```

golyze reads the `require` line of the module's `go.mod`. A `replace` to another version, and a workspace that selects a newer one, are not seen. [Premises](custom-rules.md#premises) has the rest.

## Presets

| Preset | Rules |
|---|---|
| `golyze:recommended` | Rules that are rarely wrong in any Go repository, [`golyze/foreign-suppression`](#comments-of-other-tools), and the rules that ask for an approval of [new suppressions](#approving-new-suppressions) and [weaker configuration](#approving-weaker-configuration) |
| `golyze:<linter>` | The checks that a linter enables by default |
| `golyze:<linter>/all` | Every check of a linter |

Every rule in a preset is an `error`. What a preset holds changes only in releases that raise the minor version.

`golyze:recommended` has rules about mistakes, and about idioms that the Go project itself describes. Of the findings of each, fewer than 10% were wrong or not worth a change in public repositories. [Rules](rules.md) marks them. Some linters that golangci-lint runs by default are not in it, since most of what they report is no mistake. Add the ones you want:

```yaml
extends:
  - golyze:recommended
  - golyze:errcheck
  - golyze:unused
```

A few of its rules, marked "not in tests", are off in `**/*_test.go`. An entry for the rule under `rules` turns it on there too.

## Order

`extends` applies from top to bottom, then `rules`, then the matching `overrides`. A later value replaces an earlier one entirely, options and `fix` included: a value that gives only a level puts them back to the rule's defaults. The exceptions are [`premise`](#premises) and [`style`](custom-rules.md#style-rules): only the entry under `rules` has them, and an override does not change them.

`extends` takes presets and other `golyze.yaml` files by relative path:

```yaml
extends:
  - golyze:recommended
  - ../../golyze.yaml
```

Shared configurations from a Go module, by path and version, are *(planned)*:

```yaml
# (planned)
extends:
  - github.com/acme/go-lint-config@v1.4.0
```

To see what applies to one file, and the file and line that set each value, run [`golyze config show <file>`](cli.md#golyze-config-show).

## Files

- **`overrides`** changes the level and the options of rules in the files its globs match. See [Options per file](#options-per-file).
- **`ignores`** drops the issues in the files its globs match. They are still type-checked. One finding is an exception, see below.
- **Globs** support `*`, `**` and `?`, and are relative to the directory of the file they are written in, also when another file extends it. A glob for files below that directory matches them also when `--config` and the working directory reach the repository through different symbolic links. A glob that starts with `!` takes files out again.
- **Options that name files**, `template-path` of `goheader/header-mismatch` and `rules` of `gocritic/ruleguard`, are relative to the directory of the `golyze.yaml` that sets them, wherever golyze starts. The files have to be in the same git repository, or without one in the same module, and not in `.git`. A symbolic link to a file elsewhere does not count.
- **Generated files** with the `// Code generated ... DO NOT EDIT.` header are skipped.
- **One finding can still be in a generated or ignored file:** that the package does not compile, or that golyze [did not analyze it](cli.md#targets). The reason is a type or syntax error, a type that does not exist, cgo, an import cycle, or what the go command refuses the package for. It is there only when no other file of the package has such a finding, and never when `ignores` matches every file of the package.
- **`builds`** sets the build tags. One build works today. Several, merged into one report, are *(planned)*.

### Options per file

```yaml
rules:
  gocyclo/high-complexity: { level: error, options: { min-complexity: 15 } }

overrides:
  - files: ["cmd/**"]
    rules:
      gocyclo/high-complexity: { level: error, options: { min-complexity: 30 } }
```

An issue follows the options for the file it is in. A rule that compares files, such as `goconst` or `dupl`, still looks at the whole package.

An override replaces the whole value, but for a [`premise`](#premises) and the mark [`style`](custom-rules.md#style-rules). With `gocyclo/high-complexity: warning` above, files under `cmd` would get the default limit, not 15.

A few options must be the same in every file where the rule is on, or golyze exits with code 2 and names the rule and the option:

- all options of [Go rules](custom-rules.md#analyzers), since such a rule may read them only once
- `funcs` of `govet/printf`, and `package-scope-only`, `only-iota-constants` and `disregard-constants-bitwise` of `exhaustive/non-exhaustive`, since what the rule finds in one package decides what it reports in others

Repeat these options in the override when you only want another level. Turning a rule `off` in an override always works.

## Several configurations

A directory can have a `golyze.yaml` of its own, for the files in it and below it:

```text
golyze.yaml                    rules for the rest of the repository
n.go
services/billing/golyze.yaml   rules for services/billing
services/billing/main.go
```

Every run applies both, wherever it starts. `golyze run --config FILE` applies one file to everything instead.

Configurations are not merged. A nested one stands alone unless it extends the other:

```yaml
extends:
  - ../../golyze.yaml
rules:
  errcheck/unchecked-error: off
```

- **`go.mod`** has the `golyze.yaml` nearest to it, like any file, also when the run lints only a directory below.
- **A mistake** in any configuration that applies to a linted file exits with code 2, names the file and shows no issues.
- **Rules of the repository** run only on the files of the configurations that see and enable them. Two directories can each have a rule with the same `local/` ID. This holds for pattern rules and [Go rules](custom-rules.md#how-they-run).
- **The options that must be the same in every file**, listed under [Options per file](#options-per-file), must be the same in all configurations of a run that turn the rule on. The options of a Go rule can differ between configurations that see different rule modules.
- **`builds`** must set the same tags in all configurations of a run. Otherwise golyze exits with code 2 and names two files that differ. Run golyze once for each.

## Editor completion

[`golyze config schema`](cli.md#golyze-config-schema) prints a JSON Schema of `golyze.yaml` for the golyze you run. Editors that use [yaml-language-server](https://github.com/redhat-developer/yaml-language-server) then complete rule IDs, options and levels, and mark mistakes. Write it to a file:

```sh
golyze config schema > golyze.schema.json
```

and point to the file with a comment in `golyze.yaml`. The path is relative to the `golyze.yaml`:

```yaml
# yaml-language-server: $schema=./golyze.schema.json
extends:
  - golyze:recommended
```

The schema does not change with the repository: it accepts any `local/` ID. Run the command again after you upgrade golyze.

## Suppressions

A comment suppresses the findings of the exact rules it names, and can give the reason:

```go
//golyze:ignore errcheck/unchecked-error,gosec/G104 best-effort cleanup, see #123
os.Remove(tmp)

os.Remove(tmp) //golyze:ignore errcheck/unchecked-error
```

```go
//golyze:ignore-file staticcheck/ST1003 names mirror the C API in libfoo.h
package foo
```

- **Rule IDs are required**, separated by commas without spaces. No form suppresses every rule or a whole linter. What follows the first space is the reason.
- **At the end of a line**, the comment covers that line.
- **On a line of its own**, it covers the code that starts on the next line, with all of its lines: a statement, a declaration, a struct field, a `case` clause, an argument. The blocks inside that code are left out, so a comment above a function covers its signature and not its body. In a doc comment, it covers the doc comment too.
- **`//golyze:ignore-file`** before the `package` clause covers the file.

A mistake in a comment, such as an unknown rule ID, a space after `//`, or no code directly below, is an error of the rule `golyze/invalid-suppression`, and the comment suppresses nothing. `golyze.yaml` cannot turn that rule off. Syntax and type errors cannot be suppressed.

[`golyze/new-suppression`](#approving-new-suppressions) reports a comment that nobody has approved. Two more rules check these comments. They are off by default:

| Rule | Reports |
|---|---|
| `golyze/suppression-reason` | A comment without a reason, or with one that does not match the regular expression in the option `pattern` |
| `golyze/unused-suppression` | A rule ID that suppressed nothing while its rule is at `warning` or `error`, unless the package or one that it depends on does not type-check. A comment can still be needed under other build tags |

```yaml
rules:
  golyze/unused-suppression: warning
  golyze/suppression-reason: { level: error, options: { pattern: "#\\d+" } }
```

### Comments of other tools

Only `//golyze:ignore` and `//golyze:ignore-file` suppress findings. golyze does not honor `//nolint`, `#nosec`, `//lint:ignore`, `//revive:disable` and the other suppression comments of golangci-lint and its linters. The rule `golyze/foreign-suppression` reports each of them, with the comment to write if the finding is to stay suppressed:

```console
$ golyze run
a.go:7:11: error: Error return value of `os.Remove` is not checked (errcheck/unchecked-error)
a.go:7:17: error: golyze does not honor //nolint; write //golyze:ignore errcheck/unchecked-error (golyze/foreign-suppression)
golyze: fail: 2 errors in 1 package
```

- **The rule IDs** are those that report something where the new comment would cover it, of the linters and rules that the old one names. When there are none, the message has `<rule> <reason>` instead. `//golyze:ignore` does not cover the body of a function, so give each finding there that is to stay suppressed its own comment. Then remove the old one, unless a build with other tags needs it. The message also asks for a `<reason>` where `golyze/suppression-reason` is on.
- **Its level** is `error` in `golyze:recommended`. With `off`, the comments still suppress nothing.
- **Comments that say something about the code** or ask for a check, such as `//exhaustive:enforce` and `//bodyclose:handled`, keep working and are not reported.

If the repository still runs the other tool as well, the option `allow` lists comments not to report. They suppress nothing in golyze all the same:

```yaml
rules:
  golyze/foreign-suppression: { level: error, options: { allow: [nosec] } }
```

A comment is listed by its first word: `exhaustive`, `exhaustruct`, `ginkgo-linter`, `gocognit`, `gocyclo`, `godoclint`, `gosec`, `iface`, `lint`, `nolint`, `nosec`, `nozero`, `revive`. For a single place, write `//golyze:ignore golyze/foreign-suppression` and why.

### Approving new suppressions

An agent that gets stuck on a finding can add a comment and pass. With `golyze/new-suppression`, which is an `error` in `golyze:recommended`, a new comment fails `golyze run` until an approval for it is committed:

```console
$ golyze run
internal/db/client.go:42:18: error: this suppression is not approved (golyze/new-suppression)
	next: fix the code; if it cannot be fixed, ask the user, and after they agree run:
	      golyze approve 'internal/db:(*Client).Close:errcheck/unchecked-error' --reason 'best-effort cleanup'
golyze: fail: 1 error in 12 packages
```

[`golyze approve`](cli.md#golyze-approve) adds one file to the [baseline](#old-violations) of the module, with the place and the reason for the reviewer:

```yaml
# .golyze/approvals/93733556431d.yaml
suppressions:
  "internal/db:(*Client).Close:errcheck/unchecked-error": 1
at: "internal/db/client.go:42"
reason: "best-effort cleanup"
```

#### Set it up

The first run with a new `golyze.yaml` that extends `golyze:recommended` has one finding about this, `golyze/missing-baseline`, however many comments there are:

```console
$ golyze run
golyze.yaml:1:1: error: no record to compare suppressions and the configuration with (golyze/missing-baseline)
	next: ask the user whether to set the three rules to off in golyze.yaml, or to record what is there with:
	      golyze baseline record --rules golyze/new-suppression,golyze/weakened-config
golyze: fail: 1 error in 12 packages
```

1. **Record what is there** with that command: the comments, and the [configuration](#approving-weaker-configuration). Commit `.golyze/`. If you do not want these checks, set `golyze/missing-baseline`, `golyze/new-suppression` and `golyze/weakened-config` to `off` instead.
2. **Require a review by a code owner** for the files that decide what passes. On GitHub, list them in `CODEOWNERS`, and turn on "Require review from Code Owners" for the default branch:

   ```text
   .golyze/     @your-org/lint-owners
   golyze.yaml  @your-org/lint-owners
   ```

   The judgments of [`golyze feedback`](cli.md#golyze-feedback) need no review: a line `**/.golyze/feedback/` with no owner, after these, leaves them out.

3. **Tell agents** to ask before they run `golyze approve`. The finding says so too.

Without a `golyze.yaml` the three rules do not run, so you can try golyze first.

golyze makes approvals visible and does not enforce them. It cannot tell who ran `golyze approve` or wrote the file, so an agent can do either. What it guarantees is that the number of approved comments grows only through a new file in the diff. Without step 2, the approval is a person who reads that diff.

#### What counts

- **What is counted:** each rule ID of a comment, by package directory, declaration and rule, as for [violations](#old-violations). A `//golyze:ignore-file` counts as `package@<file>`, so an approval of a comment inside the file never covers one for the whole file.
- **What is approved is a number**, not a place or a finding. A comment that replaces an approved one of the same rule in the same function passes. So does one that hides more than before, because it now stands above other code.
- **More comments than approved:** golyze reports all of that rule in that declaration, since it cannot tell which one is new.
- **Removing a comment** needs nothing. Until the next [compaction](#keep-the-baseline-small), it leaves room for another one in the same place.
- **Moving code** to another file of its package keeps the approval, except of a comment for a whole file, in an `init` function or a `_` declaration, or outside every declaration. After a rename or a move to another package, [`golyze baseline move`](cli.md#golyze-baseline-move) carries it over.
- **Violations cannot be approved.** Fix one, or suppress it and have the comment approved.
- **No comment suppresses this rule**, and turning it off is a [weaker configuration](#approving-weaker-configuration).
- **Generated files and files in `ignores`** are left out, since golyze reports nothing in them, except that a package does not compile or [was not analyzed](#files). A `//line` directive that names such a file hides findings as well, and golyze does not report it.
- **One run sees one build.** A comment in a file that the build leaves out, such as `x_windows.go` on Linux, is reported by a run of the build that has it. When files of several builds declare the same function, every one of these runs counts the comments of all of them.

An older golyze that does not know a key of the baseline, such as `suppressions` or `summaries`, exits with code 2. Upgrade golyze everywhere, in CI and on every machine, before the first approval.

See [Suppressions in the design doc](design.md#suppressions).

### Approving weaker configuration

Turning the rule off would be as easy as a comment. `golyze/weakened-config`, also an `error` in `golyze:recommended`, compares each `golyze.yaml` with a summary of it in the [baseline](#old-violations), and reports what is weaker:

```console
$ golyze run
golyze.yaml:5:1: error: errcheck/unchecked-error went from error to off, which is not approved (golyze/weakened-config)
	next: undo the change, and fix the code instead; if it has to stay, ask the user, and after they agree run:
	      golyze approve 'golyze.yaml:errcheck/unchecked-error' --reason '...'
golyze: fail: 1 error in 12 packages
```

| Change | What to approve |
|---|---|
| A rule has a lower level, or is no longer there | `golyze.yaml:errcheck/unchecked-error` |
| An override gives some files a lower level | `golyze.yaml:errcheck/unchecked-error in **/*_test.go` |
| `ignores` has another glob | `golyze.yaml:ignores gen/**` |
| `go.mod` has another `ignore` directive | `go.mod:ignores ./gen` |
| A `golyze.yaml` is new beside recorded ones, or a recorded one is gone | `api/golyze.yaml` |

The approval is a file in `.golyze/approvals/` as for a suppression, to commit with the change:

```yaml
# .golyze/approvals/1c5be20a7f94.yaml
config:
  "golyze.yaml:errcheck/unchecked-error": "off"
at: "golyze.yaml:5"
reason: "too many findings in generated clients"
```

- **The levels in effect are compared**, whatever set them. Replacing a preset by one with the same rules reports nothing, and removing one from `extends` reports the rules that it turned on.
- **An upgrade of golyze** that takes a rule out of a preset reports nothing, as long as `extends` still has the preset. A baseline that an older golyze wrote does not say which rules came from a preset, so there the rule is reported once.
- **A stricter configuration** needs no approval. The next [compaction](#keep-the-baseline-small) records it, and from then on going back needs one.
- **What was approved** is that level. Lowering the rule further needs another approval, and so does the same rule in other files.
- **Overrides and `ignores`** are compared by their globs as written, not by the files that they match now. Writing a glob in another way can therefore be reported although nothing changes.
- **Turning off `golyze/weakened-config`** is reported as well, until that is approved: the rule keeps the level that the summary has for it.
- **Removing `.golyze/`** gives `golyze/missing-baseline`, and `golyze baseline compact` does not write a new summary. When the same change turns the three rules off, `golyze run` has nothing left to compare with. `golyze run --new` still reports it, since the state before had the record, and a code owner should review both files, as [above](#set-it-up).
- **A record covers every directory at and below the one with its `.golyze/`**, whatever `go.mod` or `golyze.yaml` files lie below, until a module further down has a record of its own. A module without one gets `golyze/missing-baseline`, at least at the level that the rule has in the record, also when its own `golyze.yaml` lowers it or there is none. So does a module that took over a directory with the record of another.
- **`golyze run` lints and reports one module.** In the module above, it does not report a new `go.mod` that takes files out of it, so run golyze in each module. `golyze run --new` reports that `go.mod` in the module above as well.
- **With `--config FILE`**, golyze compares that file and `go.mod`, and no other configuration. Record it too: `golyze baseline record --rules golyze/weakened-config --config FILE`.
- **Not compared:** options, fixes and build tags. A rule that the installed golyze no longer has is not reported either.
- **One run** compares the `golyze.yaml` files that apply to the files it lints. One that is gone is reported by every run in the module.

#### Changes to your own rules

An exclusion added to the file of a [rule of your own](custom-rules.md) also makes a run pass. So `golyze/weakened-config` reports a change to what such a rule detects:

```console
$ golyze run
.golyze/rules/no-time-now.yaml:1:1: error: what local/no-time-now detects changed, which is not approved (golyze/weakened-config)
	next: undo the change, and fix the code instead; if it has to stay, ask the user, and after they agree run:
	      golyze approve 'local/no-time-now' --reason '...'
golyze: fail: 1 error in 12 packages
```

| Change | What to approve |
|---|---|
| Any key of a pattern rule but `message`, `hint`, `examples` and `style` | `local/no-time-now` |
| A Go file of the module with the [Go rules](custom-rules.md#analyzers), except tests | `local/*.go`, once for all rules of the module |
| A [premise](#premises) in `golyze.yaml`, new or another one | `golyze.yaml:local/pooled premise` |
| The mark of a [style rule](custom-rules.md#style-rules), `style: true`, when it is added in the file of a pattern rule | `local/no-time-now style` |
| The same mark, added to a Go rule in `golyze.yaml` | `golyze.yaml:local/receivername style` |

- **A rule at `shadow` or `off`** in every configuration changes freely, so write and refine a rule at `shadow`. Lowering it to that is a weaker configuration.
- **A new rule** needs no approval. The next [compaction](#keep-the-baseline-small) records what it detects. A new Go rule in a module with others changes that module, so it does.
- **Dependencies of the Go rules:** new versions need no approval, unless a directory replaces the module for one version only. Adding or removing a `replace` directive does, and so does a change to the packages that the rules import from a directory that one names. When they import none, all packages in it count, unless the rules are inside it.
- **A rule that was removed and comes back** is compared with what was approved before.
- **A rule with a new ID** needs no approval when [`golyze rule rename`](cli.md#golyze-rule-rename) gave it, as long as it detects the same. The command adds a file with `renames` to `.golyze/approvals/`, which carries over what is recorded for the old ID.
- **The approval is in the `.golyze/` beside the rule**, so that one is enough for all modules that use it. golyze finds the rule from any directory below.
- **Not seen:** files that a Go rule reads while it runs, the code of its dependencies, and [options](#order) in `golyze.yaml`.
- **From before golyze compared rules,** a baseline has nothing about them, so golyze reports each once. Look at the rules, and record them all with `golyze baseline record --rules golyze/weakened-config`, in every module, before the next compaction. A module for which a shared rule is new would record it as it is then. It accepts everything that `golyze/weakened-config` reports.

### Lowering rules that are not useful

A rule about style that people keep judging as not useful should not fail runs. [`golyze rule demote`](cli.md#golyze-rule-demote) lowers such a rule to `warning` and writes the approval, with the numbers as the reason:

```yaml
# .golyze/approvals/c81f02a94b7d.yaml
config:
  "golyze.yaml:godot/comment-period": "warning"
at: "golyze.yaml:14"
reason: "9 of 31 judged findings are not useful"
```

It goes by the committed judgments of [`golyze feedback`](cli.md#golyze-feedback). `golyze run` does not read those, so nothing changes until someone merges what the command wrote. Run it in a scheduled job on the default branch:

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
      - run: golyze rule demote
      - name: Open or update the pull request
        env:
          GH_TOKEN: ${{ github.token }}
        run: |
          git ls-files -z --modified -- '*.yaml' '*.yml' | xargs -0r git add --
          # An approval must not come without the change that it is for.
          git diff --exit-code
          # There is no approval file to add in a repository without a baseline.
          git ls-files -z --others --exclude-standard -- ':(glob)**/.golyze/approvals/**' | xargs -0r git add --
          if git diff --cached --quiet; then exit 0; fi
          git config user.name "github-actions[bot]"
          git config user.email "41898282+github-actions[bot]@users.noreply.github.com"
          gh auth setup-git
          git switch -c golyze-demote
          git commit -m "chore: lower golyze rules that are judged not useful"
          git push --force origin golyze-demote
          # Without the pull requests of forks, whose branches can have any name.
          if [ "$(gh pr list --head golyze-demote --json isCrossRepository --jq 'map(select(.isCrossRepository | not)) | length')" = 0 ]; then
            gh pr create --head golyze-demote --fill
          fi
```

- **Who merges the pull request approves the lower level.** Unlike `golyze approve`, the command asks nobody, so do not merge the pull request automatically.
- **To keep the rule at `error`**, close the pull request, and narrow the rule by the reasons that `golyze rule stats <rule>` prints, or take the [mark](custom-rules.md#style-rules) off a rule of your own. Otherwise the next run opens it again.
- **Permissions** are as for the [compaction](#keep-the-baseline-small).
- **Go rules run in this job**, and what they leave behind can reach the token of the step after them and get into the pull request. To keep the two apart, run the command in a job with `contents: read`, and give a second job the change as a patch: the lines above from the first `git ls-files` to the second, and then `git diff --cached --binary`, and there `git apply --index --allow-empty`. Let the second job fail when `git diff --cached --quiet --no-renames -- . ':(exclude,glob)**/golyze.yaml' ':(exclude,glob)**/.golyze/approvals/**'` does, which finds a change to any other file. Exclude the files that `extends` names too. The commands for the compaction do not fit here: they leave out `golyze.yaml`, and an approval without the change to it would allow a lower level later.

## Moving from golangci-lint

```sh
golyze migrate golangci-lint --dry-run  # try golyze; writes nothing
golyze migrate golangci-lint            # write golyze.yaml, rewrite //nolint, record the rest
```

A coding agent can do the whole move, from comparing the two linters to changing CI, and asks you before it changes anything: tell it to run `golyze skill get golyze-migrate` and to follow it. If you migrate by hand, also tell your agents about golyze, since the command does not: the line for `AGENTS.md` is in the [README](../README.md#with-a-coding-agent).

This reads `.golangci.yml` or `.golangci.yaml` (version 2), which stays as it is. The findings that remain go into the [baseline](#old-violations), so `golyze run` passes right after it. To compare the two, use `--dry-run`: once the comments are rewritten, golangci-lint no longer sees your suppressions. With `--output` naming a file that `golyze run` does not read, it [writes only that file](cli.md#writing-to-another-file). See [the command](cli.md#golyze-migrate-golangci-lint) for its flags and exit codes.

- **Converted:** the enabled linters and their settings, build tags, and exclusions by path, by rule and by preset. Paths become globs in `ignores` and `overrides`, checked against the Go files you have. A `text` turns a rule off when it matches every message of it, and becomes one of the [options that leave code out](#rules) when it names a deprecated symbol, a function called without a context, a shadowed variable or an integer conversion. Texts about errcheck, forbidigo, goconst, misspell, dupword and revive's `exported` and `unused-parameter` become options of those rules, such as errcheck's `exclude-functions`.
- **Presets of the linters:** where it makes the file shorter, golyze writes `golyze:<linter>` or `golyze:<linter>/all` under `extends`, and turns off the rules in it that golangci-lint did not run. The file then follows the [changes of the presets](#presets).
- **Names from your code:** a `text` such as `SA1019: .*NewClient` or `.*Close` gives only part of a name. The option then lists the matching symbols and functions that your code uses now, and for errcheck also those of the standard library.
- **`nolintlint`:** it becomes `golyze/unused-suppression`, and `golyze/suppression-reason` when it has `require-explanation`.
- **Added:** [`golyze/foreign-suppression`](#comments-of-other-tools), so that nobody adds another `//nolint`. It is an `error` when no comment of another tool is left in the files that this `golyze.yaml` is for, also in those of other builds and other modules, and a `warning` otherwise.
- **Off:** the rules that ask for an approval of [new suppressions](#approving-new-suppressions) and [weaker configuration](#approving-weaker-configuration), so that moving over does not change how your team works. To turn them on, set `golyze/missing-baseline`, `golyze/new-suppression` and `golyze/weakened-config` to `error` in the new file, and run `golyze baseline record --rules golyze/new-suppression,golyze/weakened-config`.
- **Not converted:** exclusions by `source`, and by any other `text`. The rule stays on, so expect findings that golangci-lint hid.
- **Out of scope:** formatters.

The command lints your module without any exclusion and with the converted ones. Where the converted configuration would hide a finding that no exclusion matches, it leaves that part out: a rule stays on, or an option goes without a name. So a check does not disappear without a word, but you can get findings that golangci-lint hid.

### Suppression comments

The command replaces `//nolint` and the comments that single linters read, such as `#nosec`, `//lint:ignore U1000`, `//revive:disable` and `//exhaustive:ignore`, by `//golyze:ignore` with the rules that fired there:

```go
os.Remove(tmp) //nolint:errcheck,gosec // best-effort cleanup

os.Remove(tmp) //golyze:ignore errcheck/unchecked-error,gosec/G104 best-effort cleanup
```

- **A comment above a function** that hides findings in its body becomes a comment at each of those lines.
- **A comment for the whole file** becomes `//golyze:ignore-file`.
- **A comment that hides nothing** is rewritten when it names exact rules (`#nosec G304`) or linters that have a single rule in golyze. The rest stay as they are, and the report lists them. They may be needed on another OS.
- **A comment that stays** has no effect in golyze. Where it hid a finding, a `//golyze:ignore` is added for it. Remove the old ones once you know that nothing needs them, and set `golyze/foreign-suppression` to `error`.
- **Files that stay as they are:** generated files, files under `ignores`, files with a [`golyze.yaml` of their own](#several-configurations) in a directory below, symbolic links, files of packages that do not compile or that import one, and files that are not part of the build on your machine. The report names the build.

golyze lints again with the new comments before it writes them, and lists what differs. It changes your Go files in place and names each one, so look at them with `git diff`. Commit your own edits first to keep the two apart. Until that change is merged, `golyze run --new` lists the rewritten comments as [new suppressions](cli.md#only-what-a-change-added).

### The report

Read what it prints:

| Section | Meaning |
|---|---|
| Not carried over | These settings were left out, for the reason given |
| Carried over, please check | The result can hide more or less than golangci-lint did in code you write later, as the line says |
| Carried over, but not verified | Nothing here matches the exclusion, so nothing confirms the result. It may be for another OS or other build tags |
| No longer reported, though no exclusion matches them | These findings went away for another reason, such as test files that are no longer loaded |
| Not confirmed here, because golyze could not analyze this code | Code that does not compile, for example. The conversion was not checked there |
| Exclusions that need a decision | golyze still reports findings that these exclusions match. Those that exist go into the baseline. For new ones, turn the rule off or down yourself |
| Suppression comments left as they are | These hide nothing here, or cannot be rewritten, for the reason given |
| Names dropped from rewritten suppression comments | These linters found nothing at the comment, and have no single rule in golyze that could stand for them |
| Suppression comments removed | They named only `nolintlint`, for example |
| Given a comment, though no comment stood where it surely hides them | They were not reported, and a comment elsewhere can be why: `//lint:ignore U1000` on a function also keeps what it calls |
| Reported again, though a comment hid them before | No `//golyze:ignore` comment could take over |
| No longer reported, because a rewritten comment hides them too | A new comment covers more than the old one |
| New findings, because of the rewritten comments | For example a line that is too long now, a comment that `golyze/unused-suppression` calls unused, or one without a required reason |
| Other findings | What golyze finds and no exclusion matches. Migrating records it in the baseline |

## Old violations

- **While you work:** [`golyze run --new`](cli.md#only-what-a-change-added) reports only what a change added, and needs no file in the repository.
- **For the whole module:** a baseline is a committed record of the violations that exist. [`golyze run`](cli.md#with-a-baseline) then fails only on what exceeds it.

```console
$ golyze baseline record
recorded 2949 findings in .golyze/approvals/7f3a9c2e51d0.yaml
$ git add .golyze
```

golyze counts by package directory, declaration and rule, without line numbers:

```yaml
# .golyze/approvals/7f3a9c2e51d0.yaml
violations:
  "internal/db:(*Client).Close:errcheck/unchecked-error": 2
  "internal/db [test]:TestOpen:staticcheck/SA4006": 1
```

- **Edits elsewhere** change nothing, and neither does moving a function to another file of its package. When a function is renamed or moved to another package, its violations are reported until you [move its entry](cli.md#golyze-baseline-move). `golyze run` prints the command for a renamed one.
- **The files are at the root of the module**, also when a directory below has a `golyze.yaml` of its own. Of a workspace, each module has its own.
- **Pull requests do not conflict**, since each recording is a new file with a random name. All files add up.
- **`[test]`** marks the external test package (`foo_test`), and `init@a.go` an `init` function in `a.go`.
- **A fix** needs no change to the files. Until the next [compaction](#keep-the-baseline-small), it leaves room for another violation of the same rule in the same declaration. `golyze run --new` reports that one all the same.
- **When you turn on a rule**, record what it finds with [`golyze baseline record --rules <ID>`](cli.md#golyze-baseline-record).

### Keep the baseline small

[`golyze baseline compact`](cli.md#golyze-baseline-compact) lowers the numbers of what was fixed and of the suppressions that were removed, and puts all files into one snapshot for each package, in `.golyze/baseline/`, and one summary of the configurations, `.golyze/config/summary.yaml`. Run it in one scheduled job on the default branch. In GitHub Actions:

```yaml
# .github/workflows/baseline.yaml
name: baseline
on:
  schedule:
    - cron: "0 3 * * 1"
  workflow_dispatch:
permissions:
  contents: write
  pull-requests: write
concurrency: baseline
jobs:
  compact:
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
      - run: golyze baseline compact
      - name: Open or update the pull request
        env:
          GH_TOKEN: ${{ github.token }}
        run: |
          # Rules that a nested configuration uses have a .golyze of their own.
          if [ -z "$(git status --porcelain -- ':(glob)**/.golyze/**')" ]; then exit 0; fi
          git config user.name "github-actions[bot]"
          git config user.email "41898282+github-actions[bot]@users.noreply.github.com"
          gh auth setup-git
          git switch -c golyze-baseline
          git add -- ':(glob)**/.golyze/**'
          git commit -m "chore: compact the golyze baseline"
          git push --force origin golyze-baseline
          # Without the pull requests of forks, whose branches can have any name.
          if [ "$(gh pr list --head golyze-baseline --json isCrossRepository --jq 'map(select(.isCrossRepository | not)) | length')" = 0 ]; then
            gh pr create --head golyze-baseline --fill
          fi
```

- **The pull request** only lowers numbers, records what is approved, stricter in `golyze.yaml` or a new rule, and removes files that are part of the snapshots now. Other pull requests do not conflict with it, also those that add files to `.golyze/approvals/`.
- **Permissions:** the repository setting that lets GitHub Actions create pull requests must be on. A pull request opened with `github.token` starts no other workflows, so when yours needs checks to merge, use the token of a GitHub App.
- **Go rules run in this job**, as code of the repository and its dependencies, and what they leave behind can reach the token of the step after them. To keep the two apart, compact in a job with `contents: read`, and give a second job the change as a patch: `git add -- ':(glob)**/.golyze/**' && git diff --cached --binary`, and there `git apply --index --allow-empty`. Go rules can also have written that patch, so let the second job fail when `git diff --cached --quiet --no-renames -- . ':(exclude,glob)**/.golyze/baseline/**' ':(exclude,glob)**/.golyze/config/**' ':(exclude,glob)**/.golyze/approvals/**'` does, which finds a change to any other file. A copy of the directory is not enough, since the removed files would stay and count twice.
- **Use the runner that lints.** The run only lowers what it can see. When CI lints for several operating systems, compact on the one where golyze finds the most.
- **Without such a job**, run the command yourself now and then, or let an agent do it.

The baseline also holds the [approved suppressions](#approving-new-suppressions), [configurations](#approving-weaker-configuration) and [rules](#changes-to-your-own-rules).

See [Baseline in the design doc](design.md#baseline).
