# New findings

`golyze run --new` reports only the findings that your change added. Use it after an edit and in pull requests: old findings stay out of the way, and it needs no [baseline](configuration.md#old-findings).

The change is everything that differs between the working tree, uncommitted and untracked files included, and an earlier revision:

| Command | Compares with |
|---|---|
| `golyze run --new` | The merge base with the [default branch of the remote](#which-branch-a-change-is-compared-with) |
| `golyze run --new=REV` | The revision `REV` itself |

```console
$ golyze run --new
internal/ghrepo/list.go:18:15: error: unchecked error (local/errcheck)
cmd/list.go:42:9: error: unchecked error (local/errcheck)
weaker: .golyze.yaml:7: staticcheck/SA4006 went from error to off in pay/**
new suppression: internal/api/client.go:77: //golyze:ignore local/errcheck
not checked: internal/db/db_integration_test.go (excluded by its build constraints)
not compared: pkg/a (does not type-check at origin/main)
golyze: fail: 2 errors in 31 packages; new since origin/main (1925 existing not shown)
```

golyze lints the whole module before and after the change, so it also reports a finding that the change caused in a file it did not touch. Targets, as in `golyze run --new internal/...`, only narrow what is reported. The [last line](cli.md#output-formats) says what the run compared with, also when nothing is new.

**Exit codes** are those of `golyze run` and count only what is new. With `--deny-warnings`, a new finding at the `warning` level exits with 1, and an old one does not. When a rule fails on a package of the module, golyze exits with 2 even if the targets leave that package out.

> [!NOTE]
> Write the revision after a `=`. A word after `--new` is a [target](cli-run.md#targets): `--new=release` compares with the revision `release`, and `--new ./release` lints that path. When the word names a revision, golyze exits with code 2 and says how to write it, also when a path has the same name.

The lines between the findings and the last one are [messages of the run](run-messages.md).

On your machine, golyze notes [how the findings ended](#outcomes-of-findings) that it showed.

## Pull requests in CI

[Getting started](getting-started.md#run-it-in-ci) has a GitHub Actions workflow that fails a pull request that adds new findings. Those that the code already has do not fail it, and it needs no [baseline](cli-run.md#with-a-baseline). It runs this command:

```sh
golyze run --new="origin/$GITHUB_BASE_REF"
```

> [!IMPORTANT]
> Keep `fetch-depth: 0` in the workflow. By default, `actions/checkout` makes a shallow clone, in which git finds no merge base, and golyze exits with code 2.

- **The base of the pull request** is what the change is compared with. `golyze run --new` alone takes the [default branch](#which-branch-a-change-is-compared-with): for a pull request into a release branch, or into the branch of another pull request, it would report old findings of that branch, and miss those that the pull request brings back.
- **The merge commit** that `actions/checkout` checks out for a pull request can stay. golyze does not report what the default branch added in the meantime.
- **In a `go.work` workspace,** the target `work` checks [all of its modules](configuration.md#several-modules) in one step: `golyze run --new="origin/$GITHUB_BASE_REF" work`. At a root without a `go.mod`, golyze does that without a target too, and `setup-go` needs `go-version-file: go.work`.

| To | Run |
|---|---|
| Fail on new warnings too, with exit code 1 | the command above with `--deny-warnings` |
| Check the commits of a push to the default branch | `golyze run --new=REV`, with the commit before the push as `REV` |
| Check the first push of a branch, where `github.event.before` is all zeros and names no commit | `golyze run --new` |
| Fail on every finding at the `error` level that is not in the baseline | `golyze run`, or `golyze run work` for all modules of a workspace whose root is a module too |

In other CI systems, fetch the whole history and pass the commit where the change left its target branch, such as `golyze run --new="$(git merge-base origin/release-1.0 HEAD)"`. Most have a variable with the name of that branch, such as `CI_MERGE_REQUEST_TARGET_BRANCH_NAME` in GitLab. To make later runs faster, save the directory of the [cache](cli.md#cache) between them, but not from a job that runs the code of others, such as for a pull request from a fork: with Go rules, golyze runs a binary that it finds there.

## Which branch a change is compared with

golyze does not ask the remote for its default branch. It takes the first of these that there is:

1. The branch that `git clone` or `git remote set-head` recorded for the remote
2. `main`
3. `master`

A clone by `actions/checkout` has no record. With a default branch of another name, run `git remote set-head origin --auto` first. The remote is `origin`, the only one, or the one that the current branch follows.

- **Without a merge base**, as in a checkout with depth 1, golyze exits with code 2. In a shallow clone, it also does so with `--new=REV`, unless `REV` is a parent of the current commit: a new finding could pass for an old one there. Fetch the history. [Getting started](getting-started.md#run-it-in-ci) has a workflow that does.
- **In a clone of one branch,** as `git clone --depth 1 --branch feature` makes it, `git fetch` brings no other branch. golyze exits with code 2 and names the command that brings all: `git remote set-branches origin '*' && git fetch --unshallow origin`.
- **While a merge is in progress,** the change is compared with the revision that it will be compared with after the merge commit: the merge base of the default branch with the current commit and the commit that is being merged, taken together. What either of them has from the default branch is not part of the change.

## What counts as new

A finding is not new when the code before the change had:

- one on the same line;
- one with the same message elsewhere in the same declaration;
- one on a line with the same text elsewhere, as after its code moved.

| What changed | What golyze reports |
|---|---|
| Code was copied | The findings of the copy are new. A finding did not move when its code is still there, but in a file that is now generated, left out by the build, or in a directory that is no longer part of the module: `golyze run` cannot see whether the original is fixed |
| A declaration, a package or the module was renamed or moved | Nothing new: the old name or import path counts as the new one. A finding that only the new name causes is new, as when a good name became a bad one |
| The receiver of a method became a pointer, or no longer is one | Nothing new: it is the same declaration |
| Code was moved here from another module | All of its findings, in a run of this module alone. In a `go.work` workspace, name both modules as targets, such as `golyze run --new ./lib/... ./app/...`, and nothing is new. Without one, run [`golyze baseline update`](cli-baseline-update.md) in this module: it knows the moved code, and records what it had |
| A function that was already too complex got worse | Nothing new, since numbers in messages are ignored |
| An old finding got a [`//golyze:ignore`](configuration.md#suppressions) comment | Nothing of it, but another finding like it that the change added is new, in the same function too |
| Other findings are now under an old `//nolint` | The comment is not new |
| An old comment of golangci-lint or staticcheck, such as `//nolint`, was edited | The comment is not new when it names no linter or check that it did not cover before, and the code at it is the same. A new reason alone does not make it new |
| A `//nolint` on a line of its own moved to another file | It goes with the line below it, also over empty lines. When only the end of a block or of the file follows, it is new there unless its declaration moved with it |
| The change raised the `go` line of `go.mod` | The old findings that only the raise shows are not new, whatever the rule: the code before the change is linted for the later version of Go too. [A line](run-messages.md#go-went-from-121-to-127-which-shows) has their number |
| The change brought a file into the build, by its build constraint, its name or [`builds`](configuration.md#files) | The old findings of the file are not new: the code before the change is linted with the file in the build too. [A line](run-messages.md#xgo-came-into-the-build-which-shows) has their number |
| The change turned a rule on | Its old findings are not new, in a nested `.golyze.yaml` too. [A line](run-messages.md#this-change-makes-golyze-check-more-which-shows) has the number of those that are not in the baseline |
| A declaration or import with a finding in the [baseline](cli-run.md#with-a-baseline) was written or edited | The finding, although the baseline has it, unless the change [brings back](#reverts-of-a-fix) code that had it |
| The change caused a finding elsewhere, such as in a caller of a function that is deprecated now | The finding, until it is fixed or [recorded](cli-baseline-update.md) |
| [cgo fails](cli-run.md#packages-that-use-cgo) on a package in the current code | That failure, also when it failed before the change. The reason is often the machine, such as a header that is not installed, and golyze would otherwise leave the package unchecked in every run without failing |
| go cannot download a module that the current code needs, as without network or without access to a private module, or `replace` takes it from a directory where it is not checked out | That error, for the same reason, once for each module and with the number of packages that need it |

- **Configuration:** both sides use the current one. A file as it was before the change gets the `.golyze.yaml` that is now [nearest](configuration.md#several-configurations) to its place, and a package that the change moved gets the one that is nearest to its new place.
- **Submodules** are not compared: both sides use the files that are checked out.
- **Files that git ignores**, or that belong to another repository inside this one, are not compared either, since git does not have them as they were. [A line](run-messages.md#a-file-that-git-ignores) names those with findings, unless they are generated.

## Reverts of a fix

A revert of a commit that fixed [recorded](configuration.md#old-findings) findings brings back their code and their entries in `.golyze/baseline/`. These findings are not new, and [`golyze baseline update`](cli-baseline-update.md) keeps the entries:

```console
$ git revert de5956bee704
$ golyze run --new
1 finding is not new (m.go:6): the change brings back code that 4d6b789e1af0 had with this finding in the baseline, until de5956bee704 changed it
recorded: staticcheck/ST1005: 1 more existing finding
golyze: pass: 0 findings in 1 package; new since origin/main (1 existing not shown)
```

golyze looks for such a commit in the history of what the change is compared with, and follows only the first parent of a merge. The commit had the declaration with the same text, and an entry for as many findings. It does not matter whether the fix took the entry out. Without one, an entry in the change does not help, and the finding is reported. So it is also when:

- the revert does not bring back the entry, which `golyze baseline update` then [names](cli-baseline-update.md), or it brings back a declaration that is not as it was, such as one that was edited between the fix and the revert;
- the file, the package or the rule got another name between the fix and the revert;
- the package was split out into a module of its own between the fix and the revert, since its record is another file then;
- the fix is from before golyze wrote the file of each declaration into the record;
- the clone lacks the history, as a shallow or a partial one can. A line on stderr says so.

To merge such code, turn the rule off for the file with an [override](configuration.md#files) in the same pull request, which shows a `weaker:` line to the reviewer. Remove the override in the next pull request, and run `golyze baseline update` there: the code is old then.

**Without the entry,** as when the fix left it in the record and a later `golyze baseline update` took it out, the revert brings back the code alone. Run `golyze baseline update`: it refuses the finding, and when such a commit had it with an entry, says which line to write into which file:

```console
$ golyze baseline update
a.go:6:9: error: ST1005: error strings should not end with punctuation or newlines (staticcheck/ST1005)
	not recorded, since the code is new or edited since origin/main, but the record had it for the same code until ae774a0c16d7
	next: if this change reverts ae774a0c16d7, write the line ".:A@a.go": 1 into .golyze/baseline/staticcheck/ST1005.yaml, and run this command again; if not, fix the code, or add a //golyze:ignore comment with a reason
golyze: fail: 1 finding was not recorded
```

Create the file when it is gone, and commit it with the revert.

**When the revert conflicts in the record,** resolve the conflicts in the code first, then run `golyze baseline update`. It takes the numbers from before the change, so it refuses the findings that come back in the same way:

```console
$ golyze baseline update
core/c.go:3:12: error: do not panic (local/no_panic)
	not recorded, since the code is new or edited since origin/main, but the record had it for the same code until a082f5f92c68
	next: if this change reverts a082f5f92c68, write the line "core:A@c.go": 1 into .golyze/baseline/local/no_panic.yaml, run git add '.golyze/baseline/local/no_panic.yaml', and run this command again; if not, fix the code, or add a //golyze:ignore comment with a reason
resolved the conflict in the record: took the numbers of 708da94d8768 (origin/main), and applied what the change did
next: git add '.golyze/baseline/local/no_panic.yaml'
golyze: fail: 1 finding was not recorded
```

Without the `git add`, the file is still in conflict for git, and the next `golyze baseline update` takes the line out again.

## New findings in JSON

In the `json` format, the new findings are in `Issues` as always. The report also has:

| Field | Holds |
|---|---|
| `Reference` | `Commit` and `Name` of what the run compared with |
| `Existing` | The number of findings not shown |
| `NewSuppressions`, `NotChecked`, `NotCompared` | What the lines of these names say. In `NewSuppressions`, a comment that an analyzer reads by itself has the names of the analyzers as `Of`. In `NotCompared`, an entry about a single file that git ignores also has its `Filename` |
| `Recorded` | `Rule` and `Count` of each rule, when the [baseline](configuration.md#old-findings) grew |
| `Behind` | When commits of the revision that the change does not have decide what is listed: their number as `Commits`, the `MergeBase`, and the places of the new findings in code that only they changed as `Findings` |
| `RaisedGo` | `Pos`, `Text` (what follows the position) and `Rules` (a `Rule` and `Count` each) of each raised `go` line that shows old findings, when there is one |
| `IntoBuild` | For each module with old findings that show since files came into the build: the `Files`, `Text` (what follows them) and `Rules` (a `Rule` and `Count` each) |
| `Unrecorded` | For each module and reason with other old findings that `golyze run` reports only since the change: `Text`, which is the line, and `Rules` (a `Rule` and `Count` each) |
| `BroughtBack` | For each commit whose code and entries in the baseline [the change brings back](#reverts-of-a-fix): the `Commit`, the one that changed them as `Until`, and the places of the findings as `Findings` |
| `Unedited` | For each module with findings in code that the change did not edit: their places as `Findings`, and the `Command` that records them, if it [compares with the same commit](run-messages.md#the-command-that-records-old-findings) |
| `Weaker` | `Pos`, `Text` (what follows the position) and, when it is about one rule, `Rule` of each `weaker:` line, when there is one |

The `nothing to compare:` line goes to stderr. Findings at `shadow` are compared for this format only. When they are the only ones and the code before the change cannot be linted, the run does not fail: they are left out, `NotCompared` lists their directories, and stderr says why.

## Outcomes of findings

`golyze run --new` notes on your machine how the findings it showed ended, so that it can be known how often the findings of a rule are fixed. It prints nothing about it, sends nothing anywhere and writes nothing to the repository. No other command and no `golyze run` without `--new` notes anything, and neither does `--diff`.

```console
$ golyze run --new        # reports local/errcheck in list.go:18
$ golyze run --new        # after the call was checked: reports nothing
$ cat ~/.local/state/golyze/example.com/shop/outcomes.json
{"local/errcheck":{"new":1,"fixed":1,"removed":0,"suppressed":0,"rule-changed":0,"line-unchanged":0,"runs-until-gone":[1]}}
```

`new` counts the findings that a run showed for the first time. One that is gone counts under one of these, and `runs-until-gone` has the number of runs that showed it:

| Outcome | When |
|---|---|
| `fixed` | Its declaration is still there, its line changed, and nothing below applies |
| `suppressed` | A [suppression comment](configuration.md#suppressions) covers it now |
| `rule-changed` | The rule is off, or its level, its options or what it detects changed |
| `removed` | Its line, declaration or file is gone |
| `line-unchanged` | Its declaration and its line are as before: something was added on another line, or other code changed |

- **`fixed` counts too many,** because a line can change for another reason, and misses fixes on another line, such as a missing `Close` added below. Those are under `line-unchanged`.
- **What is counted:** findings at `error` and `warning`. Syntax and type errors are left out, and so are the rules about golyze's own comments and configuration, such as `golyze/suppression-reason`.
- **A finding stays open** while it is there, also when `--new` no longer shows it after a merge, and:
  - while its package does not type-check;
  - in a run that did not look for it: with another `--config`, for another build, on another branch, or when a rule failed. On a new branch, golyze first has to find it there again;
  - when its function is gone and an old finding on the same line of another function can be it under a new name.
- **[`--rules`](cli-run.md#only-some-rules) and targets** only narrow what is shown, so a run with them still notes that a finding is gone.
- **After 30 days** in which no run has found it, a finding is dropped without an outcome.

**Where:** `golyze` in `$XDG_STATE_HOME`, or `~/.local/state/golyze`, and `~/Library/Application Support/golyze` on macOS. `GOLYZE_STATE` names another directory, and a relative path starts at the current directory. It has a directory for each module path, which all checkouts of the module on the machine share:

- `outcomes.json` has the totals above, for each rule.
- `open-<checkout>.json` has the findings of one checkout that are still open: the package, declaration, rule, file and line, the commit and branch, short hashes of the line, of up to five lines on each side and of the rule's settings, how many runs showed it, and the day of the last run that found it.

The second file holds no source code. The hash of a line has 16 bits. Many texts share one, but someone who can read the file can still check a short list of guesses at a password in the line.

golyze follows symbolic links in this directory, so whoever can write there can have it write these files elsewhere. Inside a repository, a commit can bring such a link.

When golyze cannot write there, the run goes on as if it could, and `-v` says why. To delete the numbers, remove the directory of the module or the whole `golyze` directory. The next run starts from nothing. To keep none, set `GOLYZE_STATE` to a path that is not a directory, such as `/dev/null`.
