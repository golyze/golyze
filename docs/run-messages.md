# Messages of a run

Look up a line that `golyze run` printed and that is not a finding. Each heading has the words of a line, and its section says what the line means and what to do.

Most of them come from `golyze run --new`, before the last line. They are about your change, and tell what the findings alone do not show. None of them changes the exit code. `nothing to compare:`, `weaker:` and `recorded:` are about the whole change also when you name targets.

| Line | In short | Do something? |
|---|---|---|
| [`nothing to compare:`](#nothing-to-compare) | No file differs, so the run could find nothing new | Compare with an earlier commit, if you expected a change |
| [`not compared:`](#not-compared) | New findings in a package or file can be missing | Yes |
| [`not checked:`](#not-checked) | This build leaves out a file that you changed | Yes, run golyze for the other build |
| [`weaker:`](#weaker) | The change makes golyze check less | Undo it, unless you mean it |
| [`new suppression:`](#new-suppression) | The change added a suppression comment, such as `//golyze:ignore` or `#nosec` | No, it is for the reviewer |
| [`recorded:`](#recorded) | The change recorded more old findings | No, it is for the reviewer |
| [`this branch does not have 1 commit of main`](#this-branch-does-not-have-1-commit-of-main) | The branch is behind, which decides what is listed | Merge, or pass the `--new` that the line names |
| [`go.mod:3: go went from 1.21 to 1.27, which shows`](#go-went-from-121-to-127-which-shows) | The raised `go` line shows old findings | Run the command that the line names |
| [`x.go came into the build, which shows`](#xgo-came-into-the-build-which-shows) | The build has a file now, with its old findings | Run the command that the line names |
| [`this change makes golyze check more, which shows`](#this-change-makes-golyze-check-more-which-shows) | A rule that is on now, or stricter, has old findings | Run the command that the line names |
| [`the baseline no longer covers`](#the-baseline-no-longer-covers) | Old findings lost their entries in the baseline | Run the command, or undo the change to the baseline |
| [`2 findings are in code that this change did not edit`](#findings-are-in-code-that-this-change-did-not-edit) | The change caused findings elsewhere | Fix them, or record them |
| [`1 finding is not new`](#1-finding-is-not-new) | The change brings back code with its recorded finding | No |

[Other lines](#other-lines) has the last line of a run, and those that are not about a change.

## `nothing to compare:`

No file differs from the revision that golyze compares with, so the run could not have found anything new. A `pass` after this line says nothing about your code.

You also see it after a push to the default branch, whatever the last commits added, because the merge base is then the commit itself.

**What to do:** to check commits that are already there, name an earlier one with `--new=REV`:

```text
nothing to compare: no file differs from origin/main; --new=REV compares with an earlier commit
golyze: pass: 0 findings in 31 packages; new since origin/main (2 existing not shown)
```

The files are those that git tracks or would add, and submodules are left out. Their clean filters do not run, so a tree with a file that needs one, such as one in Git LFS, can get no line although it has no change. When a `not compared:` line names a file that git ignores, this one says `no other file differs`.

## `not compared:`

golyze could not compare a package with its code before the change, so it cannot tell old findings from new ones. It reports none of those in the old files of the package, and new ones can be missing.

This happens when the package did not type-check before the change, imports one that did not parse, or uses what another one declares with a type that does not exist. golyze analyzes no code of such a package, so once it is fixed all of its old findings would look new.

**When go could not download a module** that only the code before the change needs, the line says so and names up to four packages. Run the command in it, and then golyze again:

```text
not compared: p (go could not download example.com/dep@v1.0.0, which it needs at origin/main): run go mod download example.com/dep@v1.0.0, and golyze again
```

**What to do otherwise:** run `golyze run` with the package, such as `golyze run internal/db`. It lists all findings there, old ones too. Fix those that are yours.

- **Not reported:** the findings in its files, also those that the change did add there.
- **Reported all the same:** findings in a file that the change added, and added comments of golangci-lint and staticcheck ([`golyze/foreign-suppression`](configuration.md#comments-of-other-tools)) unless the package did not parse.
- **After a change of [`builds`](configuration.md#files):** the tags from before the change decide. A package that does not type-check only with the new ones, or that they brought into the build, is compared, so its errors are new.
- **Generated code:** a package also counts as not type-checking when the files that git ignores, which are taken as they are now, no longer fit the old code, as after generated code changed with its callers.
- **When the line is printed:** when there is a finding to compare that is not at `shadow`.
- **Importers:** any other package that imports one with type errors is compared, and can show old findings as new once those are fixed.

### A file that git ignores

The line can also name a file. git ignores it, as when `app` in `.gitignore`, meant for a binary, also matches `cmd/app/`. git does not have the file as it was before the change, so golyze cannot tell which of its findings are new:

```text
not compared: cmd/app/env.go (git ignores it, by the pattern app in .gitignore:1, so its 1 finding can be new): see golyze run cmd/app/env.go
nothing to compare: no other file differs from HEAD; --new=REV compares with an earlier commit
golyze: pass: 0 findings in 1 package; new since HEAD (0 existing not shown)
```

- **What to do:** run the command at the end of the line as it is, which lists the findings. It has the `--config` of the run, and starts with the settings of the build that the file needs, such as `GOFLAGS=-tags=integration`: without them, golyze would find nothing there. When git should have the file, correct the pattern or add the file with `git add -f`, and `golyze run --new` compares it.
- **Another repository:** the same goes for a file of a git repository inside this one that is no submodule, such as a clone. git would not add its files either, and the line names that repository in place of the pattern.
- **Not named:** a file without a finding that `golyze run` reports, and generated files, also in assembly.
- **More than four files:** the text format names the first three and has the number of the others.

## `not checked:`

The change added or edited a Go or assembly file that this build leaves out, by its build constraints or its name (`x_linux.go`, `x_amd64.s`). golyze did not lint it.

**What to do:** run golyze again for a build that has the file, such as `GOOS=linux golyze run --new` or `GOFLAGS=-tags=integration golyze run --new`. Without `--new`, it would also report their old findings that are not in the [baseline](cli-run.md#with-a-baseline). A file that this build leaves out too is listed again. Generated files, files in `ignores`, and files that golyze never lints, such as those in `vendor`, are not listed.

A file with `//go:build ignore`, such as a generator for `go run`, or one only for an older Go stays listed, since no build has it. The line then only says that golyze did not lint the file. Do not set the tag `ignore`: files of the standard library have it too, and no longer type-check with it.

## `weaker:`

The change makes golyze check less than before. The line is there so that a reviewer sees it. `--rules` does not narrow the list.

**What to do:** undo it when you did not mean it, as when an override got lost in a merge. When you did, leave the line for the reviewer.

| What the change did | Example of the line |
|---|---|
| Lowered the level of a rule, in `rules` or in an override | `.golyze.yaml:7: staticcheck/SA4006 went from error to off in pay/**` |
| Removed an entry from `extends`. The line has the number of rules that this leaves lower | `golyze:recommended is no longer extended: 50 rules are off, 2 went to warning` |
| Added a glob to `ignores`, or an `ignore` directive to `go.mod` | `user/** is ignored` |
| Lowered the `go` line in `go.mod`, which turns off a rule at `warning` or `error` that needs a newer Go. golyze then does not say that a rule of your own with a [premise](custom-rules.md#premises) is no longer needed | `go went from 1.26 to 1.20: 12 rules are off` |
| Lowered the version of a required module in `go.mod`, or dropped the module, so that the premise of a rule of your own at `warning` or `error` no longer holds. A version that was raised is not listed, since premises are for that | `example.com/lib went from v1.5.0 to v1.1.0: 1 rule is off` |
| Added a `.golyze.yaml` below another one that may check less, or removed one | `pay has a configuration of its own: .golyze.yaml does not apply there` |
| Moved a package or a module to where rules that were at `warning` or `error` for it are off or lower. The line names the configuration of the old place | `svc/.golyze.yaml:1: svc/api moved to api: govet/printf went from error to off` |
| Added a nested `go.mod` | `tools is a module of its own: a run in this module does not check it` |
| Changed the code of the [Go rules](custom-rules.md) while one of them is at `warning` or `error`. golyze cannot tell which rule uses which code, so the line also appears when the change only adds a rule or edits a comment | `the code of the Go rules changed: check that no older rule detects less` |
| Changed the premise of a rule of your own at `warning` or `error` | `local/no-exit detects something else than before` |

- **Shared configurations:** when several configurations extend a file, what the file makes weaker in the same way for all of them is one line. A glob ends with `from` and a directory when it is relative to another directory than that of the file that the line names.
- **What golyze compares:** the files as git has them before the change with those of the working tree. Files that git ignores and that a rule of your own is read from, such as generated code, are taken as they are now.
- **An added `.golyze.yaml`** has no line when golyze can tell that it checks as much. It then extends the one above it, lowers or ignores nothing, and leaves the options, premises and code of the rules that are on there, and `builds`, as they are. The same holds for what applied to code that the change moved there. So after a line about moved code, add a `.golyze.yaml` that extends the one above and sets the rules that the line names, with the options that they had. When the moved code had other options for a rule than the file above gives it, the added file has a line whatever it says, since golyze cannot tell which options check less. Keep the options that the code had then, and leave the line for the reviewer.
- **What counts as moved:** a package whose old directory has no Go files left, to the directory where most of the files that git takes for renamed went. When git takes none of them for renamed, since the change also rewrote them, golyze takes a new package for the old one if its directory has the same name and it declares at least half of the same names, and no other package fits. A single file that moved to another package, a part that was split off and a copy are not listed.
- **Globs are compared as they are written.** A rewrite that gives a rule or `ignores` another glob is therefore listed, also when it matches the same files, such as `gen` for `gen/**`.
- **Not listed:** a new version of a module that the [Go rules](custom-rules.md) require, although an analyzer from it can detect less, a rule of your own that was only renamed, what an upgrade of golyze changed in a preset, and the first `.golyze.yaml` of a module. Fixes are not compared, and options and `builds` only for an added `.golyze.yaml`.
- **When golyze cannot read the configuration from before the change,** it says so on stderr and lists nothing.

## `new suppression:`

The change added a `//golyze:ignore` or `//golyze:ignore-file` comment, or one that an analyzer reads by itself, such as `#nosec`. The line lets a reviewer read the reason:

```text
new suppression: internal/db/client.go:42: //golyze:ignore local/errcheck best-effort cleanup
new suppression: internal/db/dump.go:17: // #nosec G304 (a suppression comment of gosec)
```

**What to do:** nothing, when the comment gives a reason. A `//golyze:ignore` without one is a finding of [`golyze/suppression-reason`](configuration.md#suppressions).

**A comment of an analyzer** hides findings only when that analyzer is one of your [Go rules](custom-rules.md#analyzers). The line does not say whether it is, nor whether the comment hides anything. golyze knows the comments of checklocks, exhaustive, exhaustruct, forbidigo, ginkgolinter, gocognit, gocyclo, godoclint, gosec, iface, makezero, nilerr and revive, each `//lint:ignore` for a name that is no check of staticcheck, and a `//nolint` for contextcheck, errortype, ireturn or nilaway when you have a rule with that name.

A comment that moved with its code is not new, and neither is one at the end of a line when the same comment left another line of that file. A `//nolint`, or a `//lint:ignore` for staticcheck, hides nothing, so an added one is a new finding of [`golyze/foreign-suppression`](configuration.md#comments-of-other-tools) instead.

## `recorded:`

The change recorded more old findings of a rule in the baseline than there were, as when it turns on a rule. The line names the rule and the number: `recorded: staticcheck/SA1019: 27 more existing findings`.

**What to do:** nothing, when you ran `golyze baseline update` for that. A reviewer can look at the new entries in `.golyze/baseline/`.

## `this branch does not have 1 commit of main`

`REV` in `--new=REV` has commits that your branch does not have, because it moved on since the branch was cut. You see this when you run the command of the CI workflow in a branch that is behind:

```text
this branch does not have 1 commit of main, and lines about what only that commit changed are left out; to compare with where the branch started, pass --new=1d7101035c1b
golyze: pass: 0 findings in 1 package; new since main (1 existing not shown)
```

**What to do:** merge the branch of `REV`, or pass the `--new` that the line ends with. Do not fix findings that a commit of `REV` has already fixed.

- **Left out** are the lines `weaker:`, `recorded:`, `new suppression:` and `the change brings back code` about what only commits of `REV` did, such as a rule that they turned on. What the branch did itself is still listed: golyze compares with the merge base for it.
- **Findings** are still compared with `REV`. One that a commit of `REV` fixed counts as new in a branch without that commit, and the line names such code: `1 finding is in code that only that commit changed (m.go:3)`.
- **The same mistake on both sides:** a finding that your branch added is new, also when a commit of `REV` that it lacks added one like it elsewhere.
- **No line** when none of this applies, or when the two branches have no merge base or several. The other lines then have all that differs from `REV`, and a finding like one that `REV` added can count as existing. Merge the branch of `REV` to see it. In a shallow clone that lacks the merge base, golyze [exits with code 2](new-findings.md#which-branch-a-change-is-compared-with) instead.

## `go went from 1.21 to 1.27, which shows`

The change raised the `go` line of `go.mod`, and some rules find more in code for a newer Go. The findings are in old code, not in yours. The line starts with the place in `go.mod`, and has their number by rule, without those that are in the baseline already. It counts them as the baseline does:

```text
go.mod:3: go went from 1.21 to 1.27, which shows 1 finding in code from before this change (govet/printf 1); golyze run fails on it until golyze baseline update records it, and go test can fail on it too
golyze: pass: 0 findings in 1 package; new since HEAD (1 existing not shown)
```

**What to do:** leave that code as it is, and run [the command](cli-baseline-update.md) as the line has it. When golyze does not run in the module of the `go.mod`, the command changes to the directory of the module first, as in `(cd 'api' && golyze baseline update)`. For findings in files that only some builds have, it has a setting such as `GOOS=linux`, and after a run with `--config`, that flag. After `--new=REV`, the line can name [no command](#the-command-that-records-old-findings). Until then, `golyze run` fails on the findings, or lists them when all are at `warning`.

- **With `go test`:** the last part is there when findings of `govet` are among them. `go test` runs some of the vet checks itself and does not read the baseline, so fix what it reports.
- **A rule that fails on the old code:** golyze also lints it with the old `go` line, for this number. A rule that returns an error there is not in the line, since golyze cannot tell how many of its findings the raise shows. A `golyze: at HEAD:` line on stderr says why it failed, with the revision in place of `HEAD`.

## `x.go came into the build, which shows`

The change brought a file into the build that golyze did not check before, so its old findings are neither new nor recorded. This happens when the change edited a build constraint or [`builds`](configuration.md#files), or renamed the file. Examples are a file that lost its `//go:build integration`, or that was `x_windows.go`.

```text
x.go came into the build, which shows 1 finding in code from before this change (govet/printf 1); golyze run fails on it until golyze baseline update records it, and go test can fail on it too
golyze: pass: 0 findings in 1 package; new since HEAD (1 existing not shown)
```

**What to do:** the same as for [a raised `go` line](#go-went-from-121-to-127-which-shows). Leave the code as it is, and run the command as the line has it.

- **Still new:** what the change wrote in the file, and a finding that another part of the change causes there, such as a call of a function that it also deprecated.
- **Other files:** a finding that the file causes in them is new, as any that the change causes elsewhere. Examples are a function that only a removed stub called, which is unused now, and a caller of a function that the file marks as deprecated. After a change of `builds`, such a finding is an old one, since golyze lints the code before the change with the tags of now, and the line `this change makes golyze check more` has it.
- **A stub that the change took out of the build,** such as one with `//go:build !integration` that declares the same functions, is left out for this comparison, since the old code would not compile with both.
- **When the old findings are new all the same:** when the code before the change does not type-check with the file in the build, also by a change of `builds`, or when git does not take the file for a renamed one, since the change rewrote most of it.

## `this change makes golyze check more, which shows`

The change turned a rule on, or made one stricter, and old code has findings of it that are not in the baseline. `golyze run` did not fail on them before the change and does now, so it would fail on the default branch after the merge:

```text
this change makes golyze check more, which shows 12 findings in code from before this change (modernize/any 12); golyze run fails on them until golyze baseline update records them
golyze: pass: 0 findings in 31 packages; new since origin/main (13 existing not shown)
```

**What to do:** run the [command](#the-command-that-records-old-findings) as the line has it, and commit the files that it changes.

- **What makes golyze check more:** a rule that is on now, or at `error` and no longer at `warning`, an override or a glob in `ignores` that is gone, other options or `builds`, code that moved to where more rules apply, an edited [rule of your own](custom-rules.md), and a [premise](custom-rules.md#premises) that holds now.
- **What the number has:** each old finding that `golyze run` reports now and did not report before, with the configuration and the baseline of then. A finding on which it already failed before the change is not in it, so a repository that uses only `--new` sees the first line when it turns a rule on, and never the second. The lines above, about a raised `go` line and files that came into the build, have their findings alone.
- **On a branch that lacks commits of `REV`,** only what the branch itself did counts, not what these commits did to the configuration and the baseline.
- **When golyze cannot lint the code before the change with the configuration that it had,** it says so on stderr, and the lines are missing.

## `the baseline no longer covers`

The change took away entries of the baseline that old findings need, renamed or moved the code of these findings, or made a directory with them a module of its own, which has its own baseline. As with the line above, `golyze run` would fail on them after the merge:

```text
the baseline no longer covers 1 finding in code from before this change (govet/assign 1); golyze run fails on it until golyze baseline update records it
```

**What to do:** run the [command](#the-command-that-records-old-findings) as the line has it, and commit the files that it changes. If the change was not meant to touch the baseline, as in a conflict that was resolved the wrong way, undo that instead.

A module that has both lines names the same command in both. What the [number](#this-change-makes-golyze-check-more-which-shows) counts is the same too.

When a sparse checkout leaves the baseline out of the working tree, the line is there too, and the old findings fail `golyze run`. Another line then names the command that brings the baseline back. `golyze baseline` and `golyze baseline update` print only that one and exit with 2:

```text
golyze: git has .golyze/baseline/staticcheck/SA4000.yaml, which the working tree leaves out, as in a sparse checkout, so the recorded findings are not known here: run git sparse-checkout add .golyze
```

## `findings are in code that this change did not edit`

The change caused findings elsewhere, such as in the callers of a function that it deprecated. The line names the places:

```text
2 findings are in code that this change did not edit (main.go:6, main.go:10): fix them if you can; to accept them as existing findings instead, run this and commit the files that it changes: golyze baseline update
golyze: fail: 2 errors in 1 package; new since origin/main (0 existing not shown)
```

**What to do:** fix them when you can. Otherwise run the command at the end of the line, which [records](cli-baseline-update.md) them, and the run no longer fails on them.

- **Files that only some builds have:** the command then starts with the settings of the build that has them, such as `GOOS=linux golyze baseline update` for `app_linux.go`. Run it as it is, also on another system: without them it would record nothing there. golyze goes by the build constraints and the names of the files with the findings. For a finding in a file of every build that only one build shows, as when the function is deprecated in `lib_linux.go`, set `GOOS` yourself.
- **Not named:** the findings that the command refuses. These are the ones in code that the change wrote or edited, and code that does not compile. Neither are those in a file that git ignores, since golyze cannot tell whether the change wrote them. The command does record them, and [names the file](cli-baseline-update.md).
- **No line** although there are such findings: when the command would write nothing, as for a package that did not type-check before.
- **No command** in the line: when it would compare with [another commit](#the-command-that-records-old-findings) than the run.
- **More than four places:** the text format names the first three and has the number of the others.

## `1 finding is not new`

The change brings back code together with its entries in the baseline, [as a revert does](new-findings.md#reverts-of-a-fix). The line goes on with the place, as in `(m.go:6): the change brings back code`, and names the last commit that had both, and the one that changed them.

**What to do:** nothing, when you meant to revert. Otherwise fix the finding.

## The command that records old findings

The `golyze baseline update` in these lines, and in the one about recorded findings that are gone, never records a finding that the run reports in code that the change wrote. Run it as the line has it: it starts with the settings of the run that it needs, such as `GOOS=linux` for a file of that system, or `GOWORK=off` for a module that `go.work` does not use.

The lines name it only when it compares with the same commit as the run, as after `golyze run --new`, or with a `REV` that is the merge base with the default branch. Otherwise it could record or refuse other findings than the line is about, and the line only says when it records them:

```text
this change makes golyze check more, which shows 2 findings in code from before this change (modernize/any 2); golyze run fails on them until they are fixed or recorded; golyze baseline update records them when it compares with the same commit as this run
```

- **On a branch from the default branch,** `golyze run --new` without `REV` names the command.
- **When `REV` is the commit that the whole branch started from,** as with `--new=origin/release` in a pull request into a release branch, pass it on with [`--base REV`](cli-baseline-update.md). With a later commit, such as `HEAD` after a few commits, `--base` would record what is wrong in the earlier commits of the branch.
- **During a cherry-pick,** the command compares with `HEAD` and the run does not. Commit first.

A line that ends with `until it is fixed or recorded` is about a module for which the command would write nothing, as when a package did not type-check before.

The line about [code that the change did not edit](#findings-are-in-code-that-this-change-did-not-edit) is left out in that case. The one about findings that are gone is there only with a command.

## Other lines

| Line | What it says |
|---|---|
| `golyze: pass:`, `golyze: fail:` | [How the run ended](cli.md#the-outcome). It is always the last line |
| `golyze: error: the run did not finish` | golyze could not do it, and a line above says why. The [exit code](cli.md#exit-codes) is 2 |
| `... in the baseline not shown` | The run left out [recorded findings](cli-run.md#with-a-baseline) |
| `not linted: 1 other module (sub)` | [Another module](cli-run.md#what-a-run-leaves-out) needs a run of its own |
| `not linted: 1 directory that go cannot import (a b)` | go does not allow [the name of the directory](cli-run.md#what-a-run-leaves-out) |
| `not analyzed because of errors: 1 package (a)` | More findings can appear once [the package compiles](cli-run.md#code-that-does-not-compile) |
| `3 recorded findings are gone; run: golyze baseline update` | You fixed old findings, or renamed or moved their code, and [the record](cli-run.md#with-a-baseline) has to follow |
| `3 findings are recorded without a file` | An older golyze wrote [the record](cli-run.md#with-a-baseline) |
| `is not needed in this module`, `is no longer needed` | [The premise](cli-run.md#rules-that-are-not-needed) of a rule does not hold |
| `golyze: the type check has been running on` | A package or rule takes [more than 10 seconds](cli-run.md#slow-runs) |
| `golyze: slow:` | The run needs [more memory](cli-run.md#slow-runs) than it may use |
