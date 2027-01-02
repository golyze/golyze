# `golyze baseline update`

`golyze baseline update` makes the record of old findings match the code. It records what a rule finds that you turned on, takes out what was fixed, and refuses what your change added.

```console
$ golyze baseline update
pay/pay.go:58:41: error: ST1005: error strings should not be capitalized (staticcheck/ST1005)
	not recorded, since the code is new or edited since origin/main
	next: fix the code, or add a //golyze:ignore comment with a reason
staticcheck/ST1005: 2 more, 1 fewer
local/errcheck: no recorded violations left
golyze: fail: 1 finding was not recorded
```

It makes the [record of existing findings](configuration.md#old-findings) match the code of the module that the current directory is in or, with [targets](cli-run.md#targets), of what they name. Commit the files in `.golyze/baseline/` that it changes. It compares with the code before the change, which it finds as [`golyze run --new`](new-findings.md) does:

- **It records** the findings at `error` and `warning` that are above the record and not in new code. That covers a rule that was turned on, an upgrade of golyze that finds more, an API that became deprecated, and a function that was renamed or moved, also to another file.
- **It lowers** the numbers of the declarations that the change edited, removed or moved, and those that the change itself recorded. When no Go or assembly file differs from the code before, it lowers those of the whole module. Elsewhere, a number stays when the record had it before the change too. The last line then says how many of them are too high: `golyze: pass: recorded what the change did; 1 recorded finding is gone from other code`. There is nothing to do about them on that branch. The file of a rule without findings goes, and so does one of a `local/` rule that does not exist.
- **It refuses** a finding in new code, also when it would fit in the recorded number. Code that [a revert](new-findings.md#reverts-of-a-fix) brings back with its entries is not new. It writes the rest, lists what it refused, with the revision that it compared with, and exits with 1. When that is the merge base with the default branch and your change started from another commit, as on a release branch, pass that commit with `--base`: what the release branch added before is old code then.
- **It keeps** what the commits of the branch have recorded, as on a release branch with code of its own, while the code is as it was in the last commit that changed the record of the rule. While a merge is in progress, that includes the commits of the branch that is merged, and in a rebase, those up to the commit that it stopped at. Commit what `--base` recorded before the next update without it: the record alone does not show who wrote an entry, so the update takes out one that no commit has, and says so: `1 taken out that was not committed`.
- **It drops** the entries of a directory that has its own `go.mod` now. The module there has a record of its own.

A finding is in new code when the code before the change did not have it, and the change wrote or edited the declaration or import that it is in. An old finding stays old when its line is edited. A function that was renamed or moved, with the same text or most of its lines, brings its findings along, except those on lines that the change also rewrote. A finding that it did not have under its old name is in new code.

**With targets**, such as `golyze baseline update ./api/... ./server/...` at the root of a workspace, or `golyze baseline update work` for all of its modules, it updates the record of each module that they reach, and leaves the numbers of other code as they are. With a file, those are the numbers of its declarations. `--rules` narrows it to some rules in the same way.

| Flag | Meaning |
|---|---|
| `--base REV` | Compare with this revision, instead of the merge base with the remote's default branch or, without a remote or during a cherry-pick, `HEAD` |
| `--config FILE` | Use this configuration for every file, as `golyze run` does |
| `--rules ID,...` | Update only the numbers of these rules |
| `--drop-off-rules` | Also drop the records of files where their rule is off |

- **After a conflict in the record**, in a merge or a rebase, run the command in the module, without targets or `--rules`. For each file of the record that is in conflict, also one that a side deleted, it takes the numbers from the code before the change and applies what the change did, whichever side is in the file. It names the commit, and the files to `git add`:

  ```text
  resolved the conflict in the record: took the numbers of 9ed06df966ca (origin/main), and applied what the change did
  next: git add '.golyze/baseline/staticcheck/S1003.yaml'
  ```

  During a `git cherry-pick`, the numbers are those of `HEAD`, since the branch that takes the commit can have a record of its own. After `git merge --squash`, commit before you run the command: git does not note which branch was merged, so until then golyze takes out what that branch had recorded.

  When the change is the revert of a fix, the entries that it brings back have to be [written by hand](new-findings.md#reverts-of-a-fix), as the output says.

  Resolve conflicts in the code first. With targets or `--rules`, or without the code before the change, as in a shallow clone, it exits with 2 and writes nothing.
- **Comments for golangci-lint or staticcheck:** when it records more findings of `golyze/foreign-suppression` than before, it names the option [`allow`](configuration.md#comments-of-other-tools). A repository that keeps golangci-lint or staticcheck lists its comments there, or each new one fails `golyze run`.
- **Files that git ignores:** when git ignores a file of the record that the command wrote, as with `local/` in `.gitignore` for the rules of your own, the output names it, with the pattern and its place. It will not be committed, so other machines, such as CI, report its findings.
- **Code that git ignores:** golyze cannot tell whether the change wrote what is in such a file, so it records its findings instead of refusing them. When it records more of a file than before, it names the file, unless that is generated. Look at the findings with the command at the end of the line, and fix those that are new:

  ```text
  not compared: cmd/app/env.go (git ignores it, by the pattern app in .gitignore:1, so the 2 findings recorded in it now can be new): see golyze baseline --findings cmd/app/env.go
  ```
- **What the run cannot see keeps its number:** rules that are off or whose [premise](custom-rules.md#premises) does not hold, packages that do not type-check and those that import them, files that are ignored or generated, functions in files that the build leaves out, such as `x_linux.go` on macOS, and code that git tracks but that is not checked out, as in a sparse checkout. `golyze run` does not call such code gone either.
- **When git does not answer**, as in the repository of another user in a container, or where git is not installed, golyze cannot tell a file that was deleted from one that is not checked out. It keeps the numbers of files that are not there, and gives git's reason:

  ```text
  kept 1 recorded finding in files that are not there, since git does not tell whether a sparse checkout leaves them out: lib/lib.go
  	exec: "git": executable file not found in $PATH
  next: make git work here, and run this command again
  ```
- **A rule that this golyze does not have** keeps its file, since a newer version may have recorded it, and an older one cannot tell that from a rule that golyze removed. The output names the version and the file. If golyze removed the rule, delete the file. When the file is in the conflict of a merge, the command exits with 2 and writes nothing: use a version that has the rule, or remove the file with `git rm`.

  ```text
  golyze/scanner-err-in-loop: kept 1 recorded finding, since golyze v0.0.9 has no such rule; only if golyze removed the rule, delete .golyze/baseline/golyze/scanner-err-in-loop.yaml
  ```
- **`--drop-off-rules`** is for a rule that is meant to stay off somewhere, such as with an override for code that nobody will change. It drops the entries that [`golyze baseline`](cli-baseline.md) counts as `(off)`, and the line of the rule says how many. With the override below, the rule is finished once the rest is fixed:

  ```yaml
  overrides:
    - files: ["old/**"]
      rules:
        modernize/slicescontains: off
  ```

  ```console
  $ golyze baseline update --drop-off-rules
  modernize/slicescontains: 1 dropped where the rule is off, no recorded violations left
  golyze: pass: the record matches the code
  ```

  - It keeps the files of rules that this golyze does not have, which `golyze baseline` counts as `(off)` too, and the entries of rules at `shadow` or whose premise does not hold, of files of `ignores` where the rule is on, and of a package with a file that does not parse. The configuration of a file alone says whether the rule is off there, also for a generated file, one that the build leaves out, or one of `ignores`.
  - A declaration that is no longer in its file goes when the rule is off in every Go file of its directory or, with no Go file left there, off for a file that would be in it.
  - With targets, it drops only in their packages. It drops nothing when the command exits with 2.
  - With `--config FILE`, that file says what is off. A looser configuration drops records that the shared one still needs.
- **One run sees one build.** If CI also lints for another OS or with other build tags, run the command there too, or with `GOOS=...` or `GOFLAGS=-tags=...`. A finding that only another build finds in a file they share is lowered away. When the build leaves out Go or assembly files, the last line has their number:

  ```text
  not checked: internal/cpu/cpu_linux.go (excluded by its build constraints)
  next: where golyze checks another build too, as CI may do, run this command there, or here with GOOS=linux, unless it already ran for that build on this code: once for each build is enough, but after a run that takes findings out of the record, run it once more for the other builds
  golyze: pass: the record matches the code of this build, which leaves out 14 Go files
  ```

  The `not checked:` line names such files that the change added or edited, and those of a package of which the command lowered the record. When the change edited a `.golyze.yaml`, or the command recorded more than before, as after a rule was turned on, it is about all of them, and has their number and the first three. Not counted are generated files and those in `ignores`, files with nothing but imports, such as a `tools.go`, and files that no build of this Go release has, such as those with `//go:build ignore`. An assembly file (`.s`) counts when it has a function and a rule that reads it is on: `govet/asmdecl`, `govet/framepointer` or a Go rule. The `not checked:` line names one that the change added or edited, but not for a lower number of Go code in its package.

  golyze does not know which builds the command ran for, so a later run can print the lines again. Once for each build is enough, unless a run takes findings out of the record. Another build may still have them, so run the command once more for the other builds after it. The `next:` line of such a run says so: `also if it ran for that build before: this run took out findings that another build may still have`. The run may also print no `next:` line, as when its build leaves out no Go file, and the other builds need another run all the same.

  This does not end when each of two builds finds something that the other one does not in the same file, such as a function that only `x_linux.go` calls and one that only `x_windows.go` calls. Each update then takes out what the other one recorded. When you see that, do what the `next:` line says for it: write [`//golyze:ignore`](configuration.md#suppressions) with a reason at such a finding, or move its code to a file of its build. Where `golyze/unused-suppression` is on, only the second one helps, and the line names no other: the build without the finding would report the comment.
- **A finding outside the module** cannot be recorded: a record has only the findings in the files of its module. That is one in a dependency that a target names, such as `example.com/dep`, or one that a [Go rule](custom-rules.md#analyzers) reports in the standard library or another module. With targets, it lists those that `golyze run` of the same packages reports. The command writes the rest, lists these with why, and exits with 1.
- **A finding in a file whose name has an invisible character**, such as a zero-width joiner, cannot be recorded either. The command lists it in the same way. Once the file has another name, the command records it.
- **Syntax and type errors** are not recorded. golyze prints them, writes the rest and exits with 1. Fix them and run it again, because they hide other findings of their packages.
- **Without the code before the change**, as outside git or in a shallow clone, it still lowers the numbers of the whole module. When there is something to record, it writes nothing and exits with 2. With `--base REV`, a shallow clone [without a merge base](new-findings.md#which-branch-a-change-is-compared-with) is an error, and nothing is written.
- **A package that did not type-check before the change** has no old findings to compare with, so the command may [write nothing and exit with 2](#packages-that-did-not-type-check).
- **After a finding was pushed to the default branch**, it is old, and the command records it: golyze cannot tell it from one that an upgrade found. `golyze run` fails until then, and the diff shows the higher number.
- **Running it again** changes nothing.

It exits with 2 and writes nothing for wrong usage or configuration, a baseline that it cannot read, that a sparse checkout leaves out of the working tree, or that changed in the meantime, and code that it could not analyze.

## Packages that did not type-check

In a package that did not type-check before the change, golyze cannot tell whether a finding above the record is new or old when it is in a declaration or import that the change wrote or edited, in a file that was there before.

- **With such a finding**, the command writes nothing and exits with 2, also when the change did not write the finding itself.
- **Without one**, it records as usual, for example the findings of a rule that was turned on in declarations that the change did not touch.
- **In a file that the change added**, a finding is refused as elsewhere.

To record in such a package:

1. Commit what makes it type-check.
2. Run `golyze baseline update --base <commit> ./pkg` with that package as the target. Without the target, this would also record what earlier commits of the branch wrote in other packages.
3. Run the command again without `--base`.
4. Check the diff. What earlier commits of the branch wrote in this package, in files that were there before, is recorded too.
