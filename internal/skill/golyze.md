---
name: golyze
description: Lint Go code with golyze and fix what it reports. Use after editing Go files, and before adding a suppression comment or changing golyze.yaml.
---

# golyze

This is about the code you change. To write a rule for the repository, run `golyze skill get golyze-rule`.

After you edit Go code, run this in its module, fix what it reports, and repeat until no finding is left:

```sh
golyze run --new
```

It shows only what was added since the remote's default branch, also in files you did not touch. `golyze run --new=HEAD` needs no remote, but misses what you already committed. `nothing to compare:` means that no file differs from the revision, as on the default branch after a push, so the run checked nothing new: compare with an earlier commit instead. Add files or directories to see less, as in `golyze run --new internal/db` or `internal/...` for all below it, but finish with a run of the whole module.

| Exit code | Meaning |
|---|---|
| 0 | Nothing at the level `error`. Findings at `warning` can still be listed: fix them too |
| 1 | Findings to fix, or code that does not compile |
| 2 | golyze could not do it. This is not a pass, also when findings are listed. stderr says why. Fix a wrong command or configuration, and tell the user what you cannot fix, such as code that golyze could not analyze. |

## Findings

Each finding is a line `file:line:column: level: message (rule)`, some with a `hint:` or `next:` line below that says what to do.

The last line is the outcome, such as `golyze: fail: 2 errors, 1 warning in 3 packages`. When it is missing, the output was cut: run golyze again on fewer packages. It also names what was not linted, such as `not linted: 1 other module (sub)`: run golyze in that module too when you changed it. golyze cannot lint a directory that go cannot import because of its name, such as `a b`: tell the user when you changed code there. After `not analyzed because of errors: 1 package (a)`, more findings can appear in `a` once the errors are fixed, in it or in a package that it imports: fix them and run golyze again. When no such error is listed, it is older than your change or in another module: `go vet ./a` shows it.

- Fix `golyze/syntax` and `golyze/typecheck` first. Other rules skip code that does not compile.
- A `golyze/typecheck` about cgo can be about this machine: a C header or a C compiler that is not installed. Do not change the code for that: tell the user what to install.
- `golyze explain <rule>` says what a rule checks, its options and its level.
- `golyze run --new --rules <rule>` shows and fixes only one rule, or several separated by commas, to work on one at a time. The last line says `only <rule>`: finish with a run of all rules.
- `golyze run --new --fix` applies the safe fixes. `--fix-suggestions` applies more, which can change what the code does: read the diff. When stderr says that fixes undo each other, do not run it again: change the lines that it names by hand. When it says that a fix deletes a comment, write the comment again where it still fits.

These lines are no findings:

- `not checked: x_windows.go`: this build leaves the file out. Run `GOOS=windows golyze run x_windows.go`, or set `GOFLAGS=-tags=<tag>` for a tag other than `ignore`.
- `not compared: internal/db`: new findings there can be missing. `golyze run internal/db` lists all of them, also old ones: fix only yours.
- `weaker:` lists what you changed that makes golyze check less, such as a lower level or a glob in `ignores`. Undo it unless the user agreed to it.
- `new suppression:` lists a comment that you added.

## When a finding cannot be fixed

Fix the code whenever you can. Otherwise propose one of these to the user:

- **For one place**, a comment with the exact rule and the reason, at the end of the line or on its own line above the statement. `//nolint` and `#nosec` do nothing here.

  ```go
  os.Remove(tmp) //golyze:ignore local/errcheck best-effort cleanup
  ```

- **For a rule that does not fit a kind of files**, such as tests, `overrides` in `golyze.yaml` instead of many comments:

  ```yaml
  overrides:
    - files: ["**/*_test.go"]
      rules:
        local/errcheck: off
  ```

golyze can report a new comment or a weaker configuration until it is approved.

## Ask the user first

Ask, and wait for the answer, before you:

- run `golyze approve` or `golyze baseline record`, also when golyze prints the command, or edit their files in `.golyze/` by hand;
- run `golyze rule demote`, which lowers rules from `error` to `warning` and writes the approval for that itself;
- run `golyze init`, which records the findings and suppressions that are there;
- change a rule that is `warning` or `error`: its level, its options, its `style` mark, the files it applies to (`overrides`, `ignores`), or its definition in `.golyze/rules`;
- take code out of the check in another way, such as `builds` or a `Code generated` header.

Never turn off a rule whose name starts with `golyze/` to get past a finding. Only the user can choose that. If you cannot ask, leave the finding and report it.

An approval is a new file in `.golyze/`, to commit with the change. golyze does not check who approved: what counts is that a person reads the file in the diff, so tell the user about it.

If the repository has `.golyze/` and you renamed a function, also run `golyze run`. It can print a `golyze baseline move` command, which keeps old findings recorded and needs no approval. It prints one command without rules only when it has a destination for everything the baseline has for the function, and else one for each rule: run those as printed, rather than leaving the rules out yourself. For a function that you moved to another package, run `golyze baseline move '<old directory>:<old name>' '<new directory>:<new name>'`, with directories from the module root.

When the user wants another name for a rule of `.golyze/rules`, run `golyze rule rename <old> <new>` with both IDs, such as `local/no-time-now`, instead of editing the files. For a rule in Go, change only the `Name` of its analyzer first.
