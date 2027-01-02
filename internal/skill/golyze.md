---
name: golyze
description: Lint Go code with golyze and fix what it reports. Use after editing Go files, and before adding a suppression comment or changing .golyze.yaml.
---

# golyze

This is about the code you change. To write a rule for the repository, run `golyze skill get golyze-rule`. To set golyze up in one, run `golyze skill get golyze-setup`, and follow that instead.

After you edit Go code, run this in its module, fix what it reports, and repeat until no finding is left:

```sh
golyze run --new
```

It shows only what was added since the remote's default branch, also in files you did not touch. `golyze run --new=HEAD` needs no remote, but misses what you already committed. `nothing to compare:` means that no file differs from the revision, as on the default branch after a push, so the run checked nothing new: compare with an earlier commit instead. Add files or directories to see less, as in `golyze run --new internal/db` or `internal/...` for all below it, but finish with a run of the whole module.

Without paths, `golyze run` and `golyze baseline update` cover the whole module from any directory in it, whatever the flags, so `golyze run --fix` can also change files outside the current directory. At the root of a `go.work` workspace without a `go.mod`, they cover all of its modules.

| Exit code | Meaning |
|---|---|
| 0 | Nothing at the level `error`. Findings at `warning` can still be listed: fix them too |
| 1 | Findings to fix, or code that does not compile |
| 2 | golyze could not do it. This is not a pass, also when findings are listed. stderr says why. Fix a wrong command or configuration, and tell the user what you cannot fix, such as code that golyze could not analyze. |

## Findings

Each finding is a line `file:line:column: level: message (rule)`, some with indented lines below that say what to do. All findings of a line of code are listed, so fix them together.

The last line is the outcome, such as `golyze: fail: 2 errors, 1 warning in 3 packages`. When it is missing, the output was cut: run golyze again on fewer packages. It also names what was not linted, such as `not linted: 1 other module (sub)`: run golyze in that module too when you changed it. `golyze run --new` names those first: after `not linted: 1 changed module (d), 3 other modules (a, b, c)`, run it in `d` too. golyze cannot lint a directory that go cannot import because of its name, such as `a b`: tell the user when you changed code there. After `not analyzed because of errors: 1 package (a)`, more findings can appear in `a` once the errors are fixed, in it or in a package that it imports: fix them and run golyze again. When no such error is listed, it is older than your change or in another module: `go vet ./a` shows it.

- Fix `golyze/syntax` and `golyze/typecheck` first. Other rules skip code that does not compile.
- When a line below an undefined name says that a file outside this build declares it, do not declare it again. Follow the `next:` line, which sets a missing build tag: `GOFLAGS` for one run. Ask the user before you change `builds` in `.golyze.yaml`, which decides what every run checks. Without a `next:` line, the file is mostly for another system: declare the name for this one too, or run golyze with that `GOOS`.
- A `golyze/typecheck` about cgo can be about this machine: a C header, a C compiler or a library for pkg-config that is not installed. Do not change the code for that: tell the user what to install. When go refuses a flag, ask the user before you set `CGO_CFLAGS_ALLOW` or the like.
- `golyze explain <rule>` says what a rule checks, its options and its level.
- `golyze run --new --rules <rule>` shows and fixes only one rule, or several separated by commas, to work on one at a time. The last line says `only <rule>`: finish with a run of all rules.
- `golyze run --new --fix` applies the safe fixes. `--fix-suggestions` applies more, which can change what the code does: read the diff. When stderr says that fixes undo each other, do not run it again: change the lines that it names by hand. When it says that a fix deletes a comment, write the comment again where it still fits; `golyze lsp` says the same in an editor message.

These lines are no findings:

- `not checked: x_windows.go`: this build leaves the file out. Run `GOOS=windows golyze run --new`, with `GOFLAGS=-tags=<tag>` instead or as well for a tag other than `ignore`, until the line no longer names the file. A file with `//go:build ignore` or only for an older Go stays named, since no build has it, and needs nothing. Keep the setting for the commands that this run leads to. `--new=HEAD` misses committed work: without a remote, use `--new=<commit>` with the commit that you started from.
- `not compared: internal/db`: new findings there can be missing. `golyze run internal/db` lists all of them, also old ones: fix only yours. When the line says that git ignores a file or that it is in another git repository, the file will not be committed: if you wrote it as source, tell the user, with the pattern or the repository.
- `recorded:` lists the rules of which your change recorded more old findings. Tell the user.
- `weaker:` lists what you changed that makes golyze check less, such as a lower level or a glob in `ignores`. Undo it unless the user agreed to it. For `svc/api moved to api`, keep the move and set the rules that the line names, or those of the `.golyze.yaml` that it names, for the new place too, with the same options. A `.golyze.yaml` that you add for that extends the one above it. For `api has a configuration of its own`, make `api/.golyze.yaml` extend the file that the line names, and take out what lowers a rule, ignores files, or gives a rule other options than it has there or had for the moved code. When these two differ for a rule, the line stays whatever you write: keep the options that the moved code had, and tell the user that the line is there because of them. For `the code of the Go rules changed`, check that no older rule in `.golyze/rules` detects less, and undo only what makes one detect less. The line also appears when a rule was only added.
- `new suppression:` lists a comment that you added, such as `//golyze:ignore` or `#nosec`, for the reviewer. The line does not say whether the comment works.
- `this branch does not have 1 commit of main`: main moved on since the branch was cut. Findings in the places that the line names are fixed there: do not fix them again. Run golyze with the `--new=<commit>` that the line ends with to see only yours, and tell the user that the branch is behind.
- `go.mod:3: go went from 1.21 to 1.27, which shows 2 findings in code from before this change`: the raised `go` line shows them, not your code. Do not edit that code for them. Run the `golyze baseline update` that the line names as it is, also with a setting such as `GOOS=linux` in front, to record them, and tell the user. When the line says `until they are fixed or recorded` and names no command, run `golyze run --new` if you gave `--new` a commit: its line can have the command. Otherwise fix the findings of your change first and run golyze again. When there are none or it still names none, tell the user, and do not choose a revision yourself. When `go test` fails on one, fix that one.
- `1 finding is not new (m.go:6): the change brings back code`: you reverted a fix together with its entries in `.golyze/baseline/`. Leave both as they are. When you did not mean to revert, fix the finding instead.
- `x.go came into the build, which shows 2 findings in code from before this change`: you edited its build constraint or `builds` in `.golyze.yaml`, or renamed it, so golyze checks the file for the first time. The findings are old: do as for the raised `go` line.
- `this change makes golyze check more, which shows 2 findings in code from before this change` or `the baseline no longer covers 2 findings in code from before this change`: you turned on a rule or made one stricter, or you renamed or moved code with recorded findings or took entries out of `.golyze/baseline/`. `golyze run` fails on them after the merge. Do as for the raised `go` line. When you did not mean to change the record, restore it instead.
- `2 findings are in code that this change did not edit (a.go:6, b.go:10)`: your change caused these findings elsewhere, such as in callers of a function that you deprecated. Fix them when you can. When you cannot, run the command at the end of the line as it is, also with a setting such as `GOOS=linux` in front, commit what it writes, and tell the user which findings you left. The other findings are in your code, or in a file that git ignores: fix those.

## When a finding cannot be fixed

Fix the code whenever you can. Otherwise propose one of these to the user:

- **For one place**, a comment with the exact rule and the reason, at the end of the line or on its own line above the statement. `//nolint` does nothing here, and a comment that an analyzer reads by itself, such as `#nosec`, does nothing to any other rule: write neither. When the repository still runs the linter that reads the comments that are there, such as golangci-lint, keep them, and propose the option `allow` of `golyze/foreign-suppression` to the user: `golyze explain golyze/foreign-suppression` describes it.

  ```go
  os.Remove(tmp) //golyze:ignore local/errcheck best-effort cleanup
  ```

- **In an assembly file** (`.s`), no comment suppresses. Propose a glob in `ignores` of `.golyze.yaml` for the file, also a generated one, or the record of old findings below.

- **For a rule that does not fit a kind of files**, such as tests, `overrides` in `.golyze.yaml` instead of many comments:

  ```yaml
  overrides:
    - files: ["**/*_test.go"]
      rules:
        local/errcheck: off
  ```

## Ask the user first

Ask, and wait for the answer, before you:

- add a suppression comment;
- edit the files in `.golyze/` by hand;
- run `golyze rule demote`, which lowers rules from `error` to `warning`;
- run `golyze init`, unless they asked you to set golyze up;
- change a rule that is `warning` or `error`: its level, its options, its `style` mark, the files it applies to (`overrides`, `ignores`), or its definition in `.golyze/rules`;
- take code out of the check in another way, such as `builds` or a `Code generated` header.

Never turn off a rule whose name starts with `golyze/` to get past a finding. Only the user can choose that. If you cannot ask, leave the finding and report it.

## The record of old findings

`.golyze/baseline/` has the findings that were there before, which `golyze run` does not show. `golyze baseline` lists how many are left. When it ends with `1 recorded finding is gone; run: ...`, run that command and list again, since code that was renamed or moved can still have the finding. Make the record match the code with this command, which you can run without asking:

```sh
golyze baseline update
```

Run it after you fixed, renamed or moved code with recorded findings, also to another file, when golyze names the command, and when the user wants a rule turned on. Commit the files that it changes with the code.

The line `1 recorded finding is gone in this build, but another one can still have it` is an exception: run the command only when your change is why the finding is gone, or when neither CI nor the user runs golyze for another build. Otherwise leave the record as it is, since the command would take out what the other build finds.

- `git ignores ...`: the files that it names will not be committed, and `golyze run` fails on their findings elsewhere, such as in CI. Tell the user, with the pattern. Do not change `.gitignore` unless they ask.
- It refuses findings in code that you wrote: `not recorded, since the code is new or edited since origin/main`. Fix those. When the code was there before you started, as on a release branch, run `golyze baseline update --base <commit>` with the commit that your work started from. Never pass one that has code of yours: that would record your own findings. Commit the record before you run plain `golyze baseline update` again, which otherwise takes the new entries out: `1 taken out that was not committed`.
- `not compared: x.go (git ignores it, ...)`: it does not refuse findings in a file that git ignores, since it cannot tell who wrote them, and has recorded them. Fix those that you wrote: the command at the end of the line lists them. If you wrote the file as source, tell the user, with the pattern.
- `not checked: x_linux.go`, or an assembly file such as `x_amd64.s`, with `next:`: this build leaves the file out, so its findings are not in the record. When CI or the user runs golyze for that build, run the command once more with the setting that the line names, such as `GOOS=linux golyze baseline update`. Otherwise it needs nothing. The other build then names files of this one. Once for each build is enough, unless a run takes findings out of the record, such as `1 fewer` or `no recorded violations left`: then run it once more for the other builds, also when that run printed no `next:` line, as when its build leaves no file out. When the builds keep taking out each other's findings, no more runs help: fix those findings, or propose to the user what the end of the `next:` line names for it.
- It cannot record a finding in a file outside the module: `not recorded`, with why. Fix the code that causes it. When you cannot, ask the user before you turn the rule off or down.
- When it writes nothing because a package `does not type-check` at the base, fix the findings in the declarations that you wrote or edited there, which `golyze run ./pkg` lists, then run `golyze baseline update` again. If some are left, ask the user before you run `golyze baseline update --base <commit> ./pkg`, with a commit where the package type-checks: that also records what the branch wrote in the package. Do not edit the record by hand.
- Your change can cause findings in code that you did not edit, such as callers of a function that you deprecated. Fix them when you can. When you leave them and the command records them, tell the user which.
- When a merge or rebase conflicts in `.golyze/baseline/`, resolve the conflicts in the code first, then run the command in the module of the record, without paths, and as the message of `golyze run` has it, also when that has a revision to compare with. It resolves those of the record, whichever side is in the files: do not take a side or edit them. Then run the `git add` that it prints. The one exception is the next point.
- A refused finding with `next: if this change reverts <commit>`, also without a conflict: when you are reverting that commit, make the edit that the line names, exactly as it is there, in a new file if there is none, run its `git add` if it names one, then the command again. When you are not, fix the finding.
- `3 findings are recorded without a file`, which an older golyze wrote: run the command that the line names, once for each build that CI or the user runs golyze for. Until then the old findings fail the run: do not fix or suppress them for that.
- `kept 1 recorded finding`, since this version `has no such rule`: another version of golyze recorded it. Leave the file, and tell the user. Delete it only when they say that golyze removed the rule. When its file is in the conflict of a merge, the message has `no such rule` too, and names the two ways out. Ask the user which one is right.
- `recorded what the change did; 1 recorded finding is gone from other code` needs nothing from you. Do not edit the record by hand.

`golyze baseline` marks with `(off)` the records of files where the rule is off, and with `(premise)` those of a rule that does not apply to the module. They do no harm. Only when the user asks you to drop them, run `golyze baseline update --drop-off-rules`: once the rule is on there again, their findings fail the run. The flag keeps the records marked `(ignored)`, which removing a line of `ignores` would bring back, and also those of a rule at `shadow` or whose premise does not hold.

When the user asks you to fix old findings of a rule, work on one directory at a time: `golyze baseline --rules <rule>` lists how many are where, and `golyze baseline --rules <rule> --findings <path>` lists them. `golyze run --rules <rule> --fix-suggestions --recorded <path>` applies the fixes that the rule offers, which you read in the diff. Fix the rest by hand, then run `golyze baseline update`. Do not apply fixes to old findings otherwise.

When the user wants another name for a rule of `.golyze/rules`, run `golyze rule rename <old> <new>` with both IDs, such as `local/no_time_now`, instead of editing the files. Change only the `Name` of its analyzer first. When a merge brings the old ID back, run the same command again.
