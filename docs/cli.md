# Command line

```sh
golyze <command> [flags] [arguments]
```

Flags can come before, between or after the arguments of a command. After `--`, everything is an argument, and `-` on its own is one too, as is `-:6`. An unknown flag, or an argument a command does not take, is a usage error.

`golyze --help` lists the commands, and `golyze <command> --help` prints the flags of one. `golyze help <command>` does the same.

| Command | What it does |
|---|---|
| `golyze run [paths]` | Lint. Without paths, the whole module that you are in |
| `golyze rule list` | List every built-in rule with a one-line description. `(recommended)` and `(modern)` mark those in `golyze:recommended` and `golyze:modern` |
| `golyze rule new <name>` | Write a [rule in Go](custom-rules.md#write-one) to start from, with a test |
| [`golyze rule add <package>[@version] ...`](#golyze-rule-add) | Add published analyzers to the rules of the repository |
| `golyze rule rename <old> <new>` | Give a rule of the repository another ID, everywhere the repository names it |
| [`golyze rule sample <rule>`](#golyze-rule-sample) | Print the findings of a rule to read, to judge whether it is right |
| [`golyze rule held <rule>`](#golyze-rule-held) | List the findings of a rule that `golyze run` holds back, and why |
| [`golyze rule stats [<rule>]`](#golyze-rule-stats) | Print what is known about the usefulness of each rule, and name those that are often not useful |
| [`golyze rule demote`](#golyze-rule-demote) | Lower style rules that are often judged not useful from `error` to `warning` |
| [`golyze feedback <rule> <file>:<line>`](#golyze-feedback) | Record whether a finding was useful |
| [`golyze baseline [paths]`](#golyze-baseline) | List the recorded violations that are left |
| [`golyze baseline update [paths]`](#golyze-baseline-update) | Make the [record of existing violations](configuration.md#old-violations) match the code |
| `golyze version` | Print the version |
| `golyze explain <rule or linter>` | What a rule checks, its options and its level |
| `golyze config show <file>` | The configuration in effect for a file, and where each value comes from |
| `golyze config schema` | Print a JSON Schema of `.golyze.yaml` for editors |
| [`golyze init`](#golyze-init) | Write a first `.golyze.yaml` for a module, a workspace or the modules below |
| [`golyze lsp`](#golyze-lsp) | Show the findings in an editor, as a language server on stdin and stdout |
| `golyze skill list` | List the [instructions for agents](#golyze-skill) |
| `golyze skill get <name>` | Print instructions for agents that match the installed version |

## `golyze explain`

```sh
golyze explain staticcheck/SA4006   # one rule
golyze explain staticcheck          # the rules of a linter, as golyze rule list lists them
```

It takes any rule ID that can appear in a finding: built-in rules, the repository's own rules, and those of golyze itself, such as `golyze/typecheck`. It prints, leaving out what a rule does not have:

- the description, and the URL of the rule's documentation;
- the options with their types and defaults;
- the level in `golyze:recommended`, whether that leaves the rule out of test files, whether the rule is in `golyze:modern`, and the level in the current directory with the line that sets it, and the `overrides` that change it for some files;
- the [premise](custom-rules.md#premises) of a rule that has one, with what the `go.mod` of the current directory's module has when it does not hold, as `config show` prints it;
- whether the rule is about style, so that [`golyze rule demote`](#golyze-rule-demote) can lower it;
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

## `golyze rule add`

```sh
golyze rule add github.com/kisielk/errcheck/errcheck
golyze rule add github.com/gostaticanalysis/nilerr@v0.1.2
```

It takes the import paths of packages with a [`go/analysis`](https://pkg.go.dev/golang.org/x/tools/go/analysis) analyzer and adds those to [the Go module in `.golyze/rules/`](custom-rules.md#use-a-published-one), which it creates when there is none. It then prints the lines that turn the rules on at `shadow`, as one block to paste, and does not edit `.golyze.yaml`.

- **Version:** without one, it is the newest, as for `go get`. For an analyzer that is there already, golyze adds nothing and names the command that changes the version. When the analyzer comes from a [shared list](custom-rules.md#share-rules-and-levels-between-repositories), golyze adds nothing either and names that list, whose module decides on the version.
- **Other versions:** as with `go get`, adding a package can upgrade or downgrade modules that the rules require already, those of other analyzers included. golyze prints a line for each of those that `go.mod` already required directly, such as `downgraded golang.org/x/tools v0.54.0 => v0.20.0`. `added` names the version that `go.mod` ends up with, and says so when that is not the version that you asked for.
- **Judgments:** it changes the source of the rules, so all that [`golyze feedback`](#golyze-feedback) recorded for the rules in this module stop counting, as after `golyze rule new`. Both commands say how many of which rules. Add all rules before you judge the findings of one.
- **Network:** it needs what `go get` needs, and uses the module cache of the `go` command.
- **Code:** it runs none of the package's code.
- **Exit code:** 0 when all analyzers were added. Otherwise 2: golyze adds those that it can and gives the reason for each of the others on stderr. The package offers no analyzer, more than one, or one that needs arguments, or the rules do not build with it.

golyze has no list of linters to choose from. An unknown name in `.golyze.yaml` says so and points here.

## `golyze rule rename`

```console
$ golyze rule rename local/no_time_now local/use_clock
renamed local/no_time_now to local/use_clock in 3 files
.golyze.yaml
.golyze/baseline/local/use_clock.yaml
internal/api/handler.go
```

It gives a [rule of your own](custom-rules.md) another ID and changes nothing else, so `golyze run` finds the same as before:

- **The rule:** change the `Name` of its analyzer first. golyze then builds the rules to read their names, and does the rest.
- **Configurations:** the `.golyze.yaml` next to the rule and every file in the repository that extends it, whatever its name, `overrides` included. Comments and formatting stay.
- **Suppressions:** `//golyze:ignore` and `//golyze:ignore-file` comments in the files under those configurations, also in files that the build leaves out. `//nolint` comments stay.
- **Judgments:** those that [`golyze feedback`](#golyze-feedback) recorded go on counting under the new ID when the `Name` is all that changed in the rules. Any other edit of their source, also of a comment, [ends judgments](#golyze-feedback). golyze renames those of the rule too, and names on stderr the files of those that do not count.
- **Outcomes:** the [findings that are open](#outcomes-of-findings) in this checkout go on under the new ID. What was counted before stays under the old one.
- **Baselines:** the file of the rule gets the new name. When both IDs have an entry, the larger number stays.

**After a merge with a branch from before the rename**, run the same command again. It gives the new ID to what that branch brought under the old one: comments, configurations, recorded violations and judgments. `golyze run` reports the comments and violations until then, and [`golyze rule stats`](#golyze-rule-stats) names the judgments that do not count.

**When a shared module renamed the rule**, take its new version instead of changing the `Name`, and run the command before or after you copy its configuration. [Share rules and levels between repositories](custom-rules.md#share-rules-and-levels-between-repositories) has the steps.

Another rule with the same ID, in a module that does not see this one, is left alone. When you lint with `--config FILE`, pass it here too: golyze then finds the rule with that configuration, and rewrites the comments of all files that no `.golyze.yaml` with another such rule applies to. What the baseline has for the other files counts for that other rule, so `golyze run --config FILE` reports it again.

It writes all files or none, and nothing outside the repository or through a symbolic link. It exits with code 2 and changes nothing when:

- one of the IDs does not start with `local/`: built-in rules keep the names that golyze gives them;
- no analyzer has the new `Name`, or one still has the old;
- the new name is no Go identifier, such as `no-quit`, which an analyzer [cannot have](custom-rules.md#analyzers);
- nothing names the old ID;
- a configuration has both IDs, or another rule has the new one;
- no configuration has the new ID, and a comment or a baseline of the repository has it, as from a rule that is gone;
- a configuration cannot be read, or names the rule in a way that golyze cannot edit, such as a YAML alias;
- the directory is in no git repository.

When a file cannot be written or changed in between, it exits with code 2 and puts back what it wrote.

Give the old ID to another rule only in a later change: within one, `golyze run --new` takes the one rule for the other.

The command reads the configurations as they are. Undo a temporary change of one first: when it does not have the rule at the rename, `golyze run` reports what its baseline has once the rule is back.

A `.golyze.yaml` that is added after the rename, or on another branch, can have something in the baseline under the old ID, also for packages that were there before. golyze then exits with code 2 until the file with `renames` tells whether that was for the renamed rule or for another one. The message has both lines to choose from. An agent has to ask the user which one it is.

## `golyze rule sample`

How often a rule finds something does not tell whether it is right. Someone has to read findings, and this picks which.

```console
$ golyze rule sample local/verify-registry
api/queries_pr_test.go:544:4: local/verify-registry: The registry of HTTP stubs is never verified.
    reg := &httpmock.Registry{}
    if tt.httpStubs != nil {
        tt.httpStubs(reg)
internal/skills/discovery/discovery_test.go:642:4: local/verify-registry: The registry of HTTP stubs is never verified. [judged: not useful]
    reg := &httpmock.Registry{}
    defer reg.Verify(t)
    reg.Register(
30 of 390 findings, 1 judged
next: for each finding, run
      golyze feedback local/verify-registry <file>:<line> --useful
      golyze feedback local/verify-registry <file>:<line> --not-useful --reason "..."
```

- **It takes findings from the code as it is**, in the whole module, at any level, `shadow` included, and also those that the [baseline](configuration.md#old-violations) allows. A finding under a suppression comment, in a file of `ignores` or in generated Go code is not one. A rule reports one finding for each line here.
- **It picks 30.** When all 30 are right, the share of wrong ones is below 10% with 95% confidence. A rule with fewer findings lists all. Two [rules of your own](custom-rules.md) with one ID, in modules that do not see each other, are two rules: 30 of each.
- **The choice depends only on the code of each finding**: its line, the declaration that the line is in, and which one it is of several with the same line there. Running it again gives the same findings, also after lines moved or another file changed.
- **A finding with a judgment that still [counts](#golyze-feedback) is marked.**
- **It names on stderr what it cannot show**: a finding of a Go rule at `shadow` [without a position in a Go or assembly file](custom-rules.md#analyzers), with its package. `golyze run` leaves it out without a message, and fails once the rule is at `warning` or `error`. The other findings are listed, and the exit code stays 0.
- It takes `--config FILE` as `golyze run` does, which the commands that it prints have too, and runs [Go rules](custom-rules.md#analyzers) as `golyze run` does. It exits with code 2 when the rule is off for every file, or about golyze's comments or configuration.

## `golyze feedback`

```console
$ golyze feedback local/verify-registry internal/skills/discovery/discovery_test.go:642 --not-useful --reason "the next line defers reg.Verify"
wrote .golyze/feedback/4be1c7a09d25.yaml
```

The file says what was judged:

```yaml
# A judgment of a finding, as `golyze feedback` records it.
rule: local/verify-registry
detects: 9f2c41d8a0b3c5e7
options: {}
useful: false
sampled: true
entry: internal/skills/discovery:TestDiscoverSkills:local/verify-registry
at: internal/skills/discovery/discovery_test.go:642
code: reg := &httpmock.Registry{}
reason: the next line defers reg.Verify
```

`code` is the line of the finding, by which golyze finds it again. Read the file before you commit it when the line can hold a secret, as for a rule about hardcoded credentials.

When several findings in one declaration have the same line, `nth` and `of` say which it is. Once one of them is added or removed, a judgment marks only the finding at its line number, if there is one, which after a removed line can be another of them.

| Flag | Meaning |
|---|---|
| `--useful` | The finding is worth fixing |
| `--not-useful` | It is not. Needs `--reason` |
| `--reason TEXT` | Why |
| `--config FILE` | Use this configuration for every file, as `golyze run` does |

- **A person or an agent** can run it, also for a finding that [`golyze rule sample`](#golyze-rule-sample) did not pick: `sampled` tells the two apart.
- **It needs no review**, since it changes neither the result of a run nor what the baseline allows. Nothing is sent anywhere.
- **Each judgment is a new file** with a random name, so two pull requests never conflict.
- **A judgment counts as long as the rule detects the same.** It no longer does, and its file can be deleted, when:
  - the source of the rules changes (not its `style`), for a rule of the repository;
  - the options in `.golyze.yaml` for the file change;
  - the rule is turned off for the file, or its [premise](custom-rules.md#premises) does not hold in the module.
- **To take a judgment back**, such as one made by mistake, delete its file, and commit that if the judgment was committed. A new judgment of the same finding replaces none. When the finding already has one that says something else, golyze names its file on stderr:

  ```text
  golyze: the finding is also judged not useful, in .golyze/feedback/4be1c7a09d25.yaml; to take a judgment back, delete its file
  ```

- **For a built-in rule**, the file has the golyze version instead of `detects`, and an upgrade does not end the judgment.
- **After a rename**, [`golyze rule rename`](#golyze-rule-rename) keeps the judgments when only the `Name` changes.
- **After a directory becomes a module of its own**, the judgments of its code count in that module, and no longer in the one above. The files can stay where they are: golyze also reads those of the modules above in the repository. New judgments go to `.golyze/feedback/` of the module that has the code.
- A place without a finding of the rule exits with code 2 and writes nothing.

To request a [code owner's review](configuration.md#new-suppressions-and-weaker-configuration) for `.golyze/` without one for each judgment, follow its line in `CODEOWNERS` with one that names no owner:

```text
.golyze/               @your-org/lint-owners
**/.golyze/feedback/
```

## `golyze rule held`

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

It lints the module and lists each finding that a `//golyze:ignore` comment, a level in `overrides`, a glob in `ignores` or a generated file keeps out of `golyze run`, with every reason that it has. With none, it says so, and exits with 0 in both cases.

- **Not held back** are findings that `golyze run` reports, that the baseline has or that the rule has at `shadow` everywhere. It only counts them.
- **Options** that `.golyze.yaml` sets are named with their lines. What an option leaves out, golyze cannot tell.
- **For a rule that can open files by itself**, it names the line, as [`golyze explain`](#golyze-explain) does. The rule may still [move to a `go.vet` file](custom-rules.md#move-a-rule-to-a-govet-file): golyze cannot tell whether a run reaches the line.
- **Where golyze never runs the rule**, it cannot tell what comes back, and prints a line instead:
  - directories whose configuration does not have the rule, such as `not run in api: api/.golyze.yaml does not have it`;
  - files that the build leaves out, also where that is every file of a directory. The run takes the tags of [`builds`](configuration.md#files) and of `GOFLAGS`;
  - the module, when the [premise](custom-rules.md#premises) of the rule does not hold there.
- **`--config FILE`** uses this configuration for every file, as `golyze run` does.

## `golyze rule stats`

```console
$ golyze rule stats
rule                      level   findings  judged  not useful  suppressed  other reports
local/errcheck            error         12       4     too few           9              1
local/require-for-errors  shadow      1025      30      0 (0%)           0              0
local/verify-registry     shadow       390      30    23 (77%)           0              2

local/verify-registry: 23 of 30 judged findings are not useful, above 10%. Narrow the rule or turn it off.
local/require-for-errors: meets the 10% bar.

On this machine, from golyze run --new:
rule                      new  fixed*  line unchanged  removed  suppressed  open  runs until gone (median)
local/errcheck             14      10               1        1           2     0                         1
* Its line changed, which can have another reason: in merged commits, 60 of 98 such changes were fixes.
  A fix on another line is under "line unchanged".
```

It lints the module and lists the rules that have a finding, a suppression or a judgment, unless the rule is off for all that was judged.

| Column | Meaning |
|---|---|
| `level` | The highest level of the rule in a linted file, and `off` where its [premise](custom-rules.md#premises) does not hold in the module |
| `findings` | The findings in the code as it is, as [`golyze rule sample`](#golyze-rule-sample) takes them |
| `judged` | The findings with a judgment that still [counts](#golyze-feedback) and that `golyze rule sample` had picked, also those fixed or suppressed since |
| `not useful` | Those of `judged` with a judgment that they are not. `too few` below 30 judged, unless every finding of the rule is judged, golyze can show all of them, and all of the module compiles |
| `suppressed` | The [suppression comments](configuration.md#suppressions) that cover a finding of the rule, at every level |
| `other reports` | The findings that were only judged although `golyze rule sample` had not picked them. Findings reported on their own are mostly bad ones, so they change no share |

- **A rule is named** when more than 10% of its judged findings are not useful, and meets the bar when less than 10% are. Only the judgments decide that, but a rule with a finding that golyze [cannot show](#golyze-rule-sample) never meets it. Such a finding is named on stderr.
- **Two [rules of your own](custom-rules.md) with one ID**, in modules that do not see each other, have a row each, with their own numbers, in the order of their directories of rules. Each row, and its verdict, names the directory relative to the module root, as in `local/noprintln (sub/.golyze/rules)`, and `--format json` has it as `Dir`. The second table counts the two as one.
- **The numbers are those of one module.** `golyze rule demote` adds up those of [all modules that share an entry](#golyze-rule-demote), so it can lower a rule that is `too few` or meets the bar here.
- **A renamed finding counts once.** A judged finding loses its judgment in `golyze rule sample`, and can be judged again, when its function is renamed or moved to another package. One outside a function (on the package clause, an import, a `_` declaration or `init`) also loses it when its file is renamed. The two judgments then count as one here and for [`golyze rule demote`](#golyze-rule-demote).
- **A removed finding can count with another.** golyze cannot tell a rename from a removal: a judgment whose function or file is gone counts together with that of a finding that has the same line elsewhere, apart from the name of the function or declaration.
- **Judgments that no longer [count](#golyze-feedback)** because the source of the rules or the options changed are in no column. A line below the table says how many files of a rule these are and which of the two changed, and `--format json` has the number as `Outdated`:

  ```text
  local/no_time_now: 30 judgments in .golyze/feedback no longer count, since the source of the rules in .golyze/rules has changed. To judge the findings again, run golyze rule sample local/no_time_now
  ```

  A file leaves the number when its finding is judged again, also under a new name, and the line is gone after the last one. Nothing has to be deleted. Files whose finding is gone are in the number only while no judgment of the rule counts. The line names a finding to judge that `golyze rule sample` does not list, and says so when the rule finds nothing now.

- **Judgments of a rule that is gone or was renamed** do not count, and golyze names their files on stderr. After a rename, [`golyze rule rename`](#golyze-rule-rename) gives them the new ID.
- **`golyze rule stats <rule>`** also prints the reasons given for `not useful`. They say how to narrow the rule.
- **The second table** has [what `golyze run --new` noted](#outcomes-of-findings) on this machine about all checkouts of the module, with the findings still `open` in any of them. It is left out where nothing was noted, as in CI.
- `--format json` prints the same numbers, and also how many findings ended as `rule-changed`.
- `--config FILE` is that of `golyze run`. The exit code is 0 whatever the numbers are, and 2 for wrong usage or code that cannot be analyzed.

## `golyze rule demote`

```console
$ golyze rule demote
staticcheck/ST1005: error -> warning (9 of 31 judged findings are not useful)
  .golyze.yaml:14
```

It lowers a style rule from `error` to `warning` when people keep judging it as not useful, and prints the numbers that speak for it. [Lowering rules that are not useful](configuration.md#lowering-rules-that-are-not-useful) has a scheduled job that runs it and opens a pull request.

- **When:** at least 30 [judgments](#golyze-feedback) of findings that `golyze rule sample` picked count and are committed, and more than 10% of them are not useful. `golyze rule stats` has the same numbers for one module, but counts judgments before they are committed. How often a rule fires or is fixed plays no role.
- **Only style rules.** `golyze explain` says whether a rule is one, and [a rule of your own](custom-rules.md#style-rules) needs a mark. Any other rule with such numbers is named and stays as it is. When an entry has the mark and another one that decides for a configuration lacks it, golyze names the latter with its line.
- **What it changes:** each entry that has the rule at `error`, also in `overrides` and in a file that `extends` names. It turns no rule off.
- **What it cannot change**, it names with the line, and the rule stays at `error` everywhere: an entry in another module or outside the repository, behind a symbolic link, or that uses a YAML alias.
- **Two rules with one ID**, in modules that do not see each other, are lowered each by its own judgments. An entry that both take from one file is not changed.
- **Modules that share an entry**, as with one `.golyze.yaml` for the repository, decide about it together, and all get the lower level. The command adds up their judgments, and prints those of each module:

  ```text
  local/noprintln: error -> warning (4 of 30 judged findings are not useful: 0 of 10 in ., 4 of 20 in lib)
    .golyze.yaml:4
  ```

  - Only a run in the module that has the file lowers the entry, or one outside of every module for a file that is in none, as at the root of a workspace without a `go.mod`. In any other module, golyze prints the command to run.
  - A module that replaces the entry with one of its own decides about its own, and does not count here.
  - It lints each module with such judgments, also one in `testdata` or below a directory that starts with `_`. It lints one that `go.work` does not use with `GOWORK=off`. When one does not compile, golyze names it on stderr, and its judgments count. When golyze cannot lint one at all, its judgments do not count: stderr has the reason, and what to run to see it.
- It does not commit. An agent asks the user before it runs the command.
- `--config FILE` is that of `golyze run`. The exit code is 0 also when there is nothing to lower, and 2 for wrong usage, outside a git repository, or for code of its module that cannot be analyzed. Nothing is written then.

## `golyze run`

```sh
golyze run                    # the whole module
golyze run internal/...       # some packages
golyze run internal/api/a.go  # one file
golyze run --new              # only what your change added
golyze run --fix              # apply the safe fixes
golyze run --fix --diff       # only show what they would change
```

| Flag | Meaning |
|---|---|
| `--format text\|json` | [Output format](#output-formats). The default is `text` |
| `--max-diagnostics N` | List only this many findings. The default is 0, which lists all |
| `--config FILE` | Use this configuration for every file instead of the `.golyze.yaml` [nearest to each](configuration.md#several-configurations) |
| `--no-cache` | Neither read nor write results in the [cache](#cache) |
| `-j N` | Parallelism. The default is the number of CPUs |
| `-v` | Print the time of each phase to stderr |
| `--timing` | Print [what each rule costs](#what-each-rule-costs) to stderr. With `-v`, every rule |
| `--deny-warnings` | Exit with 1 for an issue at the `warning` level too. See [Exit codes](#exit-codes) |
| `--new[=REV]` | Report only what was added since the merge base with the default branch, or since `REV` |
| `--rules ID,...` | Report and fix only [what these rules find](#only-some-rules) |
| `--fix` | Apply the safe [fixes](#fixes), and report what is left |
| `--fix-suggestions` | The same for the safe fixes and the suggestions |
| `--recorded` | With one of these two flags, also fix the [old findings](#fix-old-findings) that the baseline has |
| `--diff` | With `--fix` or `--fix-suggestions`, print what the fixes change as a unified diff instead of the findings, and write no file |

When the type check of a package, or a rule on it, has not returned after 10 seconds, `golyze run` says so on standard error and keeps waiting. It sets no time limit:

```text
golyze: the type check has been running on example.com/shop/token for 10s
```

The type checker of Go does not end on some invalid code, such as `unsafe.Sizeof` of a generic type that contains itself with a growing type argument, and `go build` does not end on it either. Fix the code of the named package, then run golyze again.

A run that takes longer than 10 seconds also says how far it is, after 10, 20 and 40 seconds and then every 30 seconds:

```text
golyze: 1204 of 5120 packages done after 20s, dependencies included
```

At its end it names up to three rules that cost most, and what turning each off would save:

```text
golyze: this run took 2m36s; about the CPU time that turning a rule off saves: local/wastedassign 2m18s, local/contextcheck 55s; golyze run --no-cache --timing shows what each rule costs
```

golyze starts to measure after 5 seconds, and only on 50 packages or more, so that short runs do not pay for it. The costs are therefore those of the later part of the run, without the goroutines that a rule starts. A rule is named only when the run would be about 5% shorter without it, so none is when most of the time went into loading the packages. [`--timing`](#what-each-rule-costs) measures the whole run.

A run that needs more memory than it may use spends its time freeing it. golyze takes up to half of the memory of the machine, or 75% of the memory limit of the container, and at least 3 GiB. When that is not enough, a run of more than 5 seconds says so:

```text
golyze: slow: 54% of the CPU time went into freeing memory, because the run needs more than the 6.8 GiB it may use; GOGC=off with GOMEMLIMIT=<n>GiB gives it more
```

With `GOGC` or `GOMEMLIMIT` set, golyze leaves both as they are and prints no such line.

All of these lines go to stderr, whatever `--format` says, and can change.

### Targets

What `golyze run`, `golyze baseline` and `golyze baseline update` cover depends only on the paths that you give:

- **Without paths,** they cover the whole module that the current directory is in. At the root of a [`go.work` workspace](configuration.md#several-modules) without a `go.mod`, they cover all of its modules. In any other directory without a module, `golyze run` fails, and the error has the commands for the modules below.
- **With paths,** they cover those and nothing else. Paths start at the current directory, so `./...` is all below it.

Flags do not change that. `golyze run --fix` therefore fixes files in the whole module, also when it runs in a directory below its root, and `golyze run --fix ./...` only those below the current directory. A `golyze baseline update` that a run prints has the paths and `--rules` of that run, and records nothing that the run left out.

A target is a path, with or without `./`. Several can be given together:

| Target | What it means |
|---|---|
| `internal/db/a.go` | That file |
| `internal/db` | The package in that directory |
| `internal/...` | The packages in that directory and below it. As for the go command, `...` stands for any text, so `a/.../b` and `exam...` work too |
| `example.com/m/internal/db` | An import path of the module, which works only where no such path exists |
| `work` | All modules of the [`go.work` workspace](configuration.md#several-modules), or without one the current module, where no such path exists |

- **A path wins over a package of the same name.** With a directory `net`, `golyze run net/...` lints that directory and not the packages of the standard library, and in the module `app` with a directory `app`, `app/...` is the directory. When that directory has no packages, the error says which path to use for the import path.
- **A target that starts with `...`** names no directory, so it is matched against import paths, as the go command does.
- **Letter case** is that of the disk. Where the file system ignores it, as on macOS, `./API` is the directory `api`, and findings, globs and the baseline have it by that name.
- **A symbolic link to a directory of the repository** stands for that directory: with a link `alias` to `api`, `golyze run alias/...` is `golyze run api/...`, also as the import path `example.com/m/alias`, and findings, the configuration, and the baseline have `api`. A link that leads out of the repository keeps its name.
- **A path that does not exist, that has no packages,** such as `empty/...`, **or that go cannot load from the current module** is a usage error (exit code 2). The message says what to type instead where golyze can tell.
- **A directory or package whose Go files the build all leaves out,** such as one with only `x_windows.go` on Linux, has no packages, also beside other targets. With `--new` too. It passes when [`ignores`](configuration.md#files) matches all of those files, and a [named file](#single-files) that the build leaves out is no error.

The standard library is no target. `net/http`, `std`, or a wildcard such as `crypto/...` without such a path is an error with exit code 2, and so are `all` and `...`, for which you can use `./...`. To lint it on purpose, for example to try a rule on it, run golyze in its source tree:

```sh
cd "$(go env GOROOT)/src"
golyze run --config ~/shop/.golyze.yaml --rules local/errcheck net/http
```

### Single files

For a named Go or assembly (`.s`) file, golyze loads the file's whole package, so names declared in its other files resolve, and reports the findings in that file only, apart from [errors that keep it from being checked](#code-that-does-not-compile). What the file breaks elsewhere, such as a caller in another package, is not reported.

A hook can pass the files of the module that it edited, since the run exits 0 when it skips one for a reason in this table. A deleted file, or one of [another module](#what-a-run-leaves-out), is a usage error.

| Named file | Linted |
|---|---|
| Ignored, excluded from the build, or part of a Go rule under `.golyze/rules` | No |
| Neither a Go nor an assembly file | No |
| Generated | A Go file is not, and an [assembly file](configuration.md#files) is |
| An assembly file in a directory without Go files | No |
| In `testdata`, or in another directory that `./...` skips | Yes, together with its directory. Leave fixtures out in the hook when they are not to compile |

When nothing is left to lint, the [last line](#output-formats) says why:

```console
$ golyze run README.md
golyze: pass: nothing to lint: README.md is not a Go file
```

### What a run leaves out

**Other builds.** `golyze run` checks one build, or those in [`builds`](configuration.md#files). A file that none of them includes, for example after a `//go:build` line was added to it, is not linted. Only `golyze run --new` says so for a file that the change touches, apart from [a directory without any other file](#targets) that is a target.

**Other modules.** A module below the current one is not linted either. After a target with `...`, or none, the last line names the modules that the target would cover without their `go.mod`, also those inside another one that is named, and the exit code does not change. After the target `work`, it names those below the directory of the `go.work` file, and `.` for that directory itself, that the file does not use:

```console
$ golyze run
golyze: pass: 0 findings in 1 package; not linted: 1 other module (sub)
```

- **To lint such a module**, run golyze in it, as in `(cd sub && golyze run)`. Its files and directories are targets only [in a `go.work` workspace](configuration.md#several-modules). Without one, naming them is a usage error. Below a `go.work` file that does not use the module, add it with `go work use ./sub`, or run `(cd sub && GOWORK=off golyze run)`.
- **Modules that are not named** are those in `testdata`, `vendor`, a directory that starts with `.` or `_`, one that an `ignore` directive leaves out, or the module cache of the `go` command. Where the directory of the `go.work` file has no `go.mod` for such a directive, those in `node_modules` and in other Git repositories without a module of the workspace are not named either. Of more than three, the line has the number and the first three.
- **With `--new`,** the line has all of those with a Go file, assembly file or `go.mod` that the change added, edited or removed, before the others: `not linted: 1 changed module (sub), 4 other modules (a, b, c, ...)`. Run golyze in each changed one too.

**What functions of other modules do.** Some built-in rules look at what a called function does in its body. golyze knows that for functions of the standard library and of the module that it lints, or of all modules of a `go.work` workspace. For functions of other modules it does not, also when `replace` takes the module from a directory: reading all of their bodies can make a run without a cache several times slower. The last line does not say that something was not checked:

- **Wrappers of `fmt.Printf` and the like:** `govet/printf` does not check a call such as `lib.Logf("%d", "x")`. `go vet` does, and so does `go test`, which can therefore fail after golyze passed.
- **Functions without side effects, or whose arguments come in pairs:** `staticcheck/SA4017` and `staticcheck/SA5012` miss wrong calls.
- **Functions that never return,** such as one that ends with `os.Exit`: golyze takes the code after the call for reachable, so a rule such as `govet/lostcancel` can report something that `go vet` does not.

To check such calls too, run `go vet ./...` for the rules of `govet`, and [staticcheck](https://staticcheck.dev/docs/getting-started/) for its own, for example in CI. Rules that need only a declaration work for every module, such as `staticcheck/SA1019`, which looks for `Deprecated:` comments.

**Directories that go cannot import.** go cannot import a package from a directory whose name cannot be in an import path, such as one with a space, `[` or a letter outside of ASCII, and golyze cannot lint it. After a target with `...`, the last line names these directories too, apart from those without a file to lint, and the exit code does not change:

```console
$ golyze run
golyze: pass: 0 findings in 1 package; not linted: 1 directory that go cannot import (a b)
```

A target that names such a directory, such as `./a b` or `./a b/...`, or a file in it that would be linted elsewhere, is a usage error:

```console
$ golyze run './a b'
golyze: ./a b matches no packages: malformed import path "example.com/m/a b": invalid char ' '
golyze: error: the run did not finish
```

### Code that does not compile

Most rules cannot run on a package that does not compile, that imports one that did not parse, or that uses what another one declares with a type that does not exist. The last line names those packages, since more issues can appear in them once the errors are fixed, and the exit code does not change:

```console
$ golyze run
a/b.go:4:9: error: cannot use "s" (untyped string constant) as int value in return statement (golyze/typecheck)
golyze: fail: 1 error in 1 package; not analyzed because of errors: 1 package (a)
```

It says `tests of a` when the errors leave out only test files, such as those of the package `a_test`. A package whose files are all in `ignores` is not named. Of more than three, the line has the number and the first three, and the `json` format has all of them in [`NotAnalyzed`](#the-outcome).

What golyze reports as a `golyze/typecheck` issue depends on the reason:

- **The package does not type-check:** its errors. When you named only a file, those in the other files of its package are reported too, since they keep the named file from being checked.

  Lines below an undefined name can say that a file which build constraints leave out declares it, with the constraint. Where build tags are all that is missing, one also says how to set them:

  ```text
  app/app.go:5:26: error: undefined: fx.Retention (golyze/typecheck)
  	fx/fx.go declares Retention, but //go:build test_dep leaves it out of this build
  	next: set `builds: { default: { tags: [test_dep] } }` in .golyze.yaml, or run golyze with GOFLAGS=-tags=test_dep
  ```

  `next:` comes once for each set of tags. For another system there is only the line with the file: write the declaration for this system too, or run golyze with that `GOOS`.
- **It uses what another package declares with a type that does not exist:** the first such use, with the package to fix. The package can have no error of its own, or only false ones that come from the missing type. When it has errors of its own too, golyze reports only those.
- **A package that it imports, or one that the declarations of that package need, has a syntax error and is not in the targets:** the error, with the package that has it, at each import that leads to it. In the targets, the package reports the error itself, also with `--new`, where the targets of the command count, not the whole module that golyze lints. golyze does not read the function bodies of most dependencies, so it does not see the errors in them, nor in a package that only they use.
- **An import cycle:** each import of the cycle in the targets, with the packages in order. When all of those packages are outside the targets, for example in a module that `replace` takes from a directory, the issue is at the import in a target that leads to them.
- **The go command refuses to build it:** the go command's message. go names one of the last three of these in a package at a time:
  - an import that it cannot build, such as of a module that `go.mod` does not require, at each place that imports it;
  - in a target, the import of a program;
  - in a target, the import of an internal package;
  - in a target, a `//go:embed` pattern that matches no file.
- **Only the compiler or `go test` refuses it,** in a target. golyze then still analyzes the package:
  - a `//go:embed` directive without the import of `embed`, or on something that it cannot fill;
  - a wrong `//go:linkname` directive;
  - a function without a body in a package with only Go files;
  - a test, benchmark, fuzz test or `TestMain` with a wrong signature, or a second `TestMain` in the external test package.

A use of a missing type in a generated file or a file in `ignores` is reported only when the package has no other, so that the package is not left out silently. Nothing is reported when `ignores` matches all of its files.

### Packages that use cgo

When the C compiler or cgo fails on a package, for example because a C header is not installed, golyze reports what it says as a `golyze/typecheck` issue. It lints the other packages, apart from those that depend on the C code of this one: a package that uses its C types or constants, or a constant, or a variable declared without a type, that comes from the size of such a type.

- **One file at a time:** cgo stops at the first file that fails, so an error in another file of the package can show up once that one is fixed.
- **Every run tries again,** so nothing is left in the cache once the header is there.
- **pkg-config and flags:** the same holds when `pkg-config --cflags` fails, for example because a library is not installed, and when the go command refuses a flag that a `#cgo` line or pkg-config gives to the C compiler. The issue is then at `import "C"`:

  ```text
  p/p.go:4:8: error: cgo: pkg-config: Package nosuchlib was not found in the pkg-config search path. (golyze/typecheck)
  ```

- **Generated code that does not compile:** cgo can also succeed and generate such Go code, for example from an `//export` of a generic function. golyze reports the first such error in your file, where the parameter is declared, or else at `import "C"`, unless the package has another error.

**Not reported** are an error in a `.c` file, a library that is missing, a `pkg-config --libs` that fails and a refused flag for the linker or the C++ compiler, because the Go code can be checked without them. It cannot when only the go command may run cgo on the package: the go command also builds the C code, so such an error is then one of the package. Only the go command may run cgo:

- with `CGO_CFLAGS_DISALLOW` or `CGO_CPPFLAGS_DISALLOW`;
- with a flag that `CGO_CFLAGS_ALLOW` or `CGO_CPPFLAGS_ALLOW` permits.

### With a baseline

When the module has a [baseline](configuration.md#old-violations), the issues it holds are not shown and do not change the exit code. The last line then says how many there are:

```console
$ golyze run
api/client.go:31:11: error: unchecked error (local/errcheck)
golyze: fail: 1 error in 12 packages; 2949 in the baseline not shown
```

- **Above the recorded number**, golyze shows all issues of that rule in that declaration, since it cannot tell which one is new.
- **After a rename or a move**, also to another file or with a new name of the file, the issues of the function are above the number of its new entry. When a declaration with recorded issues of the rule is gone from its file, a line below the issue names it, and [the command](#golyze-baseline-update) that takes its numbers along:

  ```text
  internal/db/client.go:42:12: error: unchecked error (local/errcheck)
  	Close is gone from internal/db/conn.go. If you renamed or moved it, run: golyze baseline update
  ```

  When the issue is in a file that only some builds have, the command starts with the settings of that build, such as `GOOS=linux golyze baseline update` for `client_linux.go`. Run it as it is, also on another system.

- **A record of an older golyze** has declarations without their files. It allows nothing, so all recorded issues fail the run, and a line says `3 findings are recorded without a file, as an older golyze did`, with the command that writes them again. Run it once for [each build](#golyze-baseline-update) that golyze checks.
- **Fixing an issue never fails a run.** When recorded issues are gone from declarations that the change edited, removed or moved, a run of the whole module says so before the last line, in the `text` format: `3 recorded findings are gone; run: golyze baseline update`. The command starts with the settings that the files of the issues need, as after a rename. When no Go file differs from what the command compares with, it counts those of the whole module, since the command then takes out all of them. Until then, another issue of the same rule in the same declaration passes too, except with `--new`.
  - **Another build can still have the issue** when it has the file too, such as one about a call to a function that differs on Windows. golyze lints one build and cannot tell, so when this one leaves out Go files, the line says so:

    ```text
    1 recorded finding is gone in this build, but another one can still have it, such as with GOOS=windows; if your change is why it is gone, or golyze checks only this build, run: golyze baseline update
    ```

    Otherwise leave the record as it is: the line fails nothing, and [the command](#golyze-baseline-update) would take out what the other build still finds. To find out, run golyze for the other build, such as `GOOS=windows golyze run`: it has a line like this one only when the issue is gone there too.
- **With files or packages as targets**, only the issues in them are judged and counted in the last line.
- **`json`** has the number in `InBaseline`, which is left out when it is 0.
- **`--new`** reports what the change wrote also when it is in the baseline, as described [below](#only-what-a-change-added).
- **A baseline that cannot be read** exits with code 2 and names the file. So does one with a symbolic link. When the file is in the conflict of a merge, the message says to run [`golyze baseline update`](#golyze-baseline-update) in the module of the file without paths, with the [`--base`](#the-command-that-records-old-issues) that a run with `--new=REV` needs, or, for a rule that this golyze does not have, to use a version that has it or to remove the file with `git rm`.

### Rules that are not needed

A rule whose [premise](custom-rules.md#premises) does not hold in a module reports nothing there, and `golyze run` says so on stderr, also with `--new` and `--fix --diff`. The exit code does not change.

- **In the `json` format**, `NotNeeded` lists the same, and is left out when there is none. `Removable` tells whether the line proposes removing the rule.
- **`--new`** judges the premise for the code before the change by the current `go.mod` too, as it judges it by the current configuration. A change that makes a premise hold, such as a new requirement, therefore adds no findings of unchanged code.

### Only some rules

`--rules` takes rule IDs, separated by commas, to look at and fix one rule at a time:

```console
$ golyze run --rules modernize/any
p.go:4:8: error: any: interface{} can be replaced by any (modernize/any)
golyze: fail: 1 error in 1 package; only modernize/any
$ golyze run --rules modernize/any --fix-suggestions
```

- Only issues of these rules are listed, fixed and counted for the exit code. Their levels, options, `overrides`, suppressions and [baseline](#with-a-baseline) stay those of `.golyze.yaml`. It works together with [`--new`](#only-what-a-change-added).
- The other rules still run, so that their comments are not reported as unused.
- It turns no rule on. An unknown ID, or a rule that is off for every linted file, is an error with exit code 2. When nothing is left to lint, only an unknown ID that does not start with `local/` is one. To tell whether a `local/` ID is a Go rule that is off, golyze builds and runs the repository's [Go rules](custom-rules.md#analyzers).
- A rule at `shadow` is no error. Its issues are only in the `json` format, and the last line says `(at shadow)`.
- Syntax and type errors are still reported, since the rules cannot run on such a package.

### Only what a change added

`golyze run --new` reports only the issues that a change added. The change is everything that differs between the working tree, uncommitted and untracked files included, and an earlier revision:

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

golyze lints the whole module before and after the change, so it also reports an issue that the change caused in a file it did not touch. Targets, as in `golyze run --new internal/...`, only narrow what is reported. The [last line](#output-formats) says what the run compared with, also when nothing is new.

**Exit codes** are those of `golyze run` and count only what is new. With `--deny-warnings`, a new issue at the `warning` level exits with 1, and an old one does not. When a rule fails on a package of the module, golyze exits with 2 even if the targets leave that package out.

> [!NOTE]
> Write the revision after a `=`. A word after `--new` is a [target](#targets): `--new=release` compares with the revision `release`, and `--new ./release` lints that path. When the word names a revision, golyze exits with code 2 and says how to write it, also when a path has the same name.

On your machine, golyze notes [how the findings ended](#outcomes-of-findings) that it showed.

### Pull requests in CI

This GitHub Actions workflow fails a pull request that adds new findings. Those that the code already has do not fail it, and it needs no [baseline](#with-a-baseline):

```yaml
# .github/workflows/golyze.yaml
name: golyze
on: pull_request
permissions:
  contents: read
jobs:
  golyze:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
        with:
          fetch-depth: 0
      - uses: actions/setup-go@v7
        with:
          go-version-file: go.mod
      # Install golyze here.
      - run: golyze run --new="origin/$GITHUB_BASE_REF"
```

> [!IMPORTANT]
> Keep `fetch-depth: 0`. By default, `actions/checkout` makes a shallow clone, in which git finds no merge base, and `golyze run --new` exits with code 2.

- **The base of the pull request** is what the change is compared with. `golyze run --new` alone takes the [default branch](#which-branch-a-change-is-compared-with): for a pull request into a release branch, or into the branch of another pull request, it would report old findings of that branch, and miss those that the pull request brings back.
- **The merge commit** that `actions/checkout` checks out for a pull request can stay. golyze does not report what the default branch added in the meantime.
- **In a `go.work` workspace,** the target `work` checks [all of its modules](configuration.md#several-modules) in one step: `golyze run --new="origin/$GITHUB_BASE_REF" work`. At a root without a `go.mod`, golyze does that without a target too, and `setup-go` needs `go-version-file: go.work`.

| To | Run |
|---|---|
| Fail on new warnings too, with exit code 1 | the command above with `--deny-warnings` |
| Check the commits of a push to the default branch | `golyze run --new=REV`, with the commit before the push as `REV` |
| Check the first push of a branch, where `github.event.before` is all zeros and names no commit | `golyze run --new` |
| Fail on every finding at the `error` level that is not in the baseline | `golyze run`, or `golyze run work` for all modules of a workspace whose root is a module too |

In other CI systems, fetch the whole history and pass the commit where the change left its target branch, such as `golyze run --new="$(git merge-base origin/release-1.0 HEAD)"`. Most have a variable with the name of that branch, such as `CI_MERGE_REQUEST_TARGET_BRANCH_NAME` in GitLab. To make later runs faster, save the directory of the [cache](#cache) between them.

### Which branch a change is compared with

golyze does not ask the remote for its default branch. It takes the first of these that there is:

1. The branch that `git clone` or `git remote set-head` recorded for the remote
2. `main`
3. `master`

A clone by `actions/checkout` has no record. With a default branch of another name, run `git remote set-head origin --auto` first. The remote is `origin`, the only one, or the one that the current branch follows.

- **Without a merge base**, as in a checkout with depth 1, golyze exits with code 2. Fetch the history, or pass `--new=REV`. [Pull requests in CI](#pull-requests-in-ci) has a workflow that does.
- **While a merge is in progress,** the change is compared with the revision that it will be compared with after the merge commit: the merge base of the default branch with the current commit and the commit that is being merged, taken together. What either of them has from the default branch is not part of the change.

### What counts as new

An issue is not new when the code before the change had:

- one on the same line;
- one with the same message elsewhere in the same declaration;
- one on a line with the same text elsewhere, as after its code moved.

| What changed | What golyze reports |
|---|---|
| Code was copied | The issues of the copy are new. An issue did not move when a changed file that is generated or that the build leaves out still has its code, since `golyze run` cannot see whether the original is fixed |
| A declaration, a package or the module was renamed or moved | Nothing new: the old name or import path counts as the new one. An issue that only the new name causes is new, as when a good name became a bad one |
| The receiver of a method became a pointer, or no longer is one | Nothing new: it is the same declaration |
| Code was moved here from another module | All of its issues, in a run of this module alone. In a `go.work` workspace, name both modules as targets, such as `golyze run --new ./lib/... ./app/...`, and nothing is new. Without one, run [`golyze baseline update`](#golyze-baseline-update) in this module: it knows the moved code, and records what it had |
| A function that was already too complex got worse | Nothing new, since numbers in messages are ignored |
| Other issues are now under an old `//nolint` | The comment is not new |
| An old `//nolint` or other comment of another tool was edited | The comment is not new when it names no linter or check that it did not cover before, and the code at it is the same. A new reason alone does not make it new |
| A `//nolint` on a line of its own moved to another file | It goes with the line below it, also over empty lines. When only the end of a block or of the file follows, it is new there unless its declaration moved with it |
| The change raised the `go` line of `go.mod` | The old issues that only the raise shows are not new, whatever the rule: the code before the change is linted for the later version of Go too. [A line](#lines-before-the-outcome) has their number |
| The change brought a file into the build, by its build constraint, its name or [`builds`](configuration.md#files) | The old issues of the file are not new: the code before the change is linted with the file in the build too. [A line](#lines-before-the-outcome) has their number |
| The change turned a rule on | Its old violations are not new, in a nested `.golyze.yaml` too. [A line](#lines-before-the-outcome) has the number of those that are not in the baseline |
| A declaration or import with an issue in the [baseline](#with-a-baseline) was written or edited | The issue, although the baseline has it, unless the change [brings back](#reverts-of-a-fix) code that had it |
| The change caused an issue elsewhere, such as in a caller of a function that is deprecated now | The issue, until it is fixed or [recorded](#golyze-baseline-update) |
| [cgo fails](#packages-that-use-cgo) on a package in the current code | That failure, also when it failed before the change. The reason is often the machine, such as a header that is not installed, and golyze would otherwise leave the package unchecked in every run without failing |

- **Configuration:** both sides use the current one. A file as it was before the change gets the `.golyze.yaml` that is now [nearest](configuration.md#several-configurations) to its place, and a package that the change moved gets the one that is nearest to its new place.
- **Submodules** are not compared: both sides use the files that are checked out.
- **Files that git ignores** are not compared either, since git does not have them as they were. [A line](#lines-before-the-outcome) names those with issues, unless they are generated.

### Reverts of a fix

A revert of a commit that fixed [recorded](configuration.md#old-violations) violations brings back their code and their entries in `.golyze/baseline/`. These violations are not new, and [`golyze baseline update`](#golyze-baseline-update) keeps the entries:

```console
$ git revert de5956bee704
$ golyze run --new
1 finding is not new (m.go:6): the change brings back code that 4d6b789e1af0 had with this finding in the baseline, until de5956bee704 changed it
recorded: staticcheck/ST1005: 1 more existing finding
golyze: pass: 0 findings in 1 package; new since origin/main (1 existing not shown)
```

golyze looks for such a commit in the history of what the change is compared with, and follows only the first parent of a merge. The commit had the declaration with the same text, and an entry for as many violations. It does not matter whether the fix took the entry out. Without one, an entry in the change does not help, and the violation is reported. So it is also when:

- the revert does not bring back the entry, which `golyze baseline update` then [names](#golyze-baseline-update), or it brings back a declaration that is not as it was, such as one that was edited between the fix and the revert;
- the file, the package or the rule got another name between the fix and the revert;
- the package was split out into a module of its own between the fix and the revert, since its record is another file then;
- the fix is from before golyze wrote the file of each declaration into the record;
- the clone lacks the history, as a shallow or a partial one can. A line on stderr says so.

To merge such code, turn the rule off for the file with an [override](configuration.md#files) in the same pull request, which shows a `weaker:` line to the reviewer. Remove the override in the next pull request, and run `golyze baseline update` there: the code is old then.

**Without the entry,** as when the fix left it in the record and a later `golyze baseline update` took it out, the revert brings back the code alone. Run `golyze baseline update`: it refuses the violation, and when such a commit had it with an entry, says which line to write into which file:

```console
$ golyze baseline update
a.go:6:9: error: ST1005: error strings should not end with punctuation or newlines (staticcheck/ST1005)
	not recorded, since the code is new or edited since origin/main, but the record had it for the same code until ae774a0c16d7
	next: if this change reverts ae774a0c16d7, write the line ".:A@a.go": 1 into .golyze/baseline/staticcheck/ST1005.yaml, and run this command again; if not, fix the code, or add a //golyze:ignore comment with a reason
golyze: fail: 1 finding was not recorded
```

Create the file when it is gone, and commit it with the revert.

**When the revert conflicts in the record,** resolve the conflicts in the code first, then run `golyze baseline update`. It takes the numbers from before the change, so it refuses the violations that come back in the same way:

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

### Lines before the outcome

Before the last line, `golyze run --new` says what the issues alone do not show. None of these lines changes the exit code, and targets do not narrow the first three:

| Line | What it says |
|---|---|
| `nothing to compare:` | No file differs from the revision, so the run could not have found anything new |
| `weaker:` | The change makes golyze check less |
| `recorded:` | The change recorded more old findings of a rule than there were |
| `this branch does not have 1 commit of main` | The revision has commits that the change does not have, and they decide what is listed |
| `go.mod:3: go went from 1.21 to 1.27, which shows` | The change raised the `go` line, for which old code has more issues |
| `x.go came into the build, which shows` | The change edited a build constraint or [`builds`](configuration.md#files), or renamed a file, so that the build has the file now, with its old issues |
| `this change makes golyze check more, which shows` | The change turned a rule on, or made one stricter, and old code has issues of it that are not in the baseline |
| `the baseline no longer covers` | The change took away entries of the baseline that old issues need, or renamed or moved the code of these issues |
| `1 finding is not new (m.go:6): the change brings back code` | The change brings back code together with its entries in the baseline, [as a revert does](#reverts-of-a-fix). The line names the last commit that had both, and the one that changed them |
| `2 findings are in code that this change did not edit` | The change caused issues elsewhere, and `golyze baseline update` can record them |
| `new suppression:` | The change added a `//golyze:ignore` or `//golyze:ignore-file` comment |
| `not checked:` | The build leaves out a Go or assembly file that the change added or edited |
| `not compared:` | A package could not be compared, so none of the issues in its old files are reported. Or git ignores a file that has issues |

**`nothing to compare:`** also comes after a push to the default branch, whatever the last commits added, because the merge base is then the commit itself. To check those commits, name an earlier one with `--new=REV`:

```text
nothing to compare: no file differs from origin/main; --new=REV compares with an earlier commit
golyze: pass: 0 findings in 31 packages; new since origin/main (2 existing not shown)
```

The files are those that git tracks or would add, and submodules are left out. Their clean filters do not run, so a tree with a file that needs one, such as one in Git LFS, can get no line although it has no change. When a `not compared:` line names a file that git ignores, this one says `no other file differs`.

**`weaker:`** shows the reviewer each of these. `--rules` does not narrow the list either.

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
- **Not listed:** a new version of a module that the [Go rules](custom-rules.md) require, although an analyzer from it can detect less, an equivalent rewrite, a rule of your own that was only renamed, what an upgrade of golyze changed in a preset, and the first `.golyze.yaml` of a module. Fixes are not compared, and options and `builds` only for an added `.golyze.yaml`.
- **When golyze cannot read the configuration from before the change,** it says so on stderr and lists nothing.

**`recorded:`** names the rule and the number, as in `recorded: staticcheck/SA1019: 27 more existing findings`.

**`this branch does not have 1 commit of main`** comes when `REV` has moved on since the branch was cut, as when you run the command of the CI workflow in a branch that is behind:

```text
this branch does not have 1 commit of main, and lines about what only that commit changed are left out; to compare with where the branch started, pass --new=1d7101035c1b
golyze: pass: 0 findings in 1 package; new since main (1 existing not shown)
```

- **Left out** are the lines `weaker:`, `recorded:`, `new suppression:` and `the change brings back code` about what only commits of `REV` did, such as a rule that they turned on. What the branch did itself is still listed: golyze compares with the merge base for it.
- **Issues** are still compared with `REV`. One that a commit of `REV` fixed counts as new in a branch without that commit, and the line names such code: `1 finding is in code that only that commit changed (m.go:3)`. Do not fix it again: merge the branch of `REV`, or pass the `--new` that the line ends with.
- **No line** when none of this applies, or when the two branches have no merge base or several. Then the other lines have all that differs from `REV`.

**`go.mod:3: go went from ... to ..., which shows`** has the number of these issues by rule, without those that are in the baseline already. It counts them as the baseline does:

```text
go.mod:3: go went from 1.21 to 1.27, which shows 1 finding in code from before this change (govet/printf 1); golyze run fails on it until golyze baseline update records it, and go test can fail on it too
golyze: pass: 0 findings in 1 package; new since HEAD (1 existing not shown)
```

- **What to do:** leave that code as it is, and run [the command](#golyze-baseline-update) as the line has it. When golyze does not run in the module of the `go.mod`, the command changes to the directory of the module first, as in `(cd 'api' && golyze baseline update)`. For issues in files that only some builds have, it has a setting such as `GOOS=linux`, and after a run with `--config`, that flag. It also has the [`--base`](#the-command-that-records-old-issues) that a run with `--new=REV` needs. Until then, `golyze run` fails on the issues, or lists them when all are at `warning`.
- **With `go test`:** the last part is there when issues of `govet` are among them. `go test` runs some of the vet checks itself and does not read the baseline, so fix what it reports.
- **A rule that fails on the old code:** golyze also lints it with the old `go` line, for this number. A rule that returns an error there is not in the line, since golyze cannot tell how many of its issues the raise shows. A `golyze: at HEAD:` line on stderr says why it failed, with the revision in place of `HEAD`.

**`x.go came into the build, which shows`** is about a file that this build left out before the change, such as one that lost its `//go:build integration`, that was `x_windows.go`, or whose tag is now one that the run sets, also since the change added it to [`builds`](configuration.md#files) in `.golyze.yaml`. golyze never checked it, so its old issues are neither new nor recorded:

```text
x.go came into the build, which shows 1 finding in code from before this change (govet/printf 1); golyze run fails on it until golyze baseline update records it, and go test can fail on it too
golyze: pass: 0 findings in 1 package; new since HEAD (1 existing not shown)
```

- **What to do:** the same as for a raised `go` line. Run the command as the line has it.
- **Still new:** what the change wrote in the file, and an issue that another part of the change causes there, such as a call of a function that it also deprecated.
- **Other files:** an issue that the file causes in them is new, as any that the change causes elsewhere. Examples are a function that only a removed stub called, which is unused now, and a caller of a function that the file marks as deprecated. After a change of `builds`, such an issue is an old one, since golyze lints the code before the change with the tags of now, and the line `this change makes golyze check more` has it.
- **A stub that the change took out of the build,** such as one with `//go:build !integration` that declares the same functions, is left out for this comparison, since the old code would not compile with both.
- **When the old issues are new all the same:** when the code before the change does not type-check with the file in the build, also by a change of `builds`, or when git does not take the file for a renamed one, since the change rewrote most of it.

**`this change makes golyze check more, which shows`** and **`the baseline no longer covers`** are about old issues on which `golyze run` did not fail before the change and does now, so that it would fail on the default branch after the merge:

```text
this change makes golyze check more, which shows 12 findings in code from before this change (modernize/any 12); golyze run fails on them until golyze baseline update records them
the baseline no longer covers 1 finding in code from before this change (govet/assign 1); golyze run fails on it until golyze baseline update records it
golyze: pass: 0 findings in 31 packages; new since origin/main (13 existing not shown)
```

- **What to do:** run the command as the line has it, and commit the files that it changes. Both lines name the same [command](#the-command-that-records-old-issues) for a module. If the change was not meant to touch the baseline, as in a conflict that was resolved the wrong way, undo that instead.
- **What makes golyze check more:** a rule that is on now, or at `error` and no longer at `warning`, an override or a glob in `ignores` that is gone, other options or `builds`, code that moved to where more rules apply, an edited [rule of your own](custom-rules.md), and a [premise](custom-rules.md#premises) that holds now.
- **What the number has:** each old issue that `golyze run` reports now and did not report before, with the configuration and the baseline of then. An issue on which it already failed before the change is not in it, so a repository that uses only `--new` sees the first line when it turns a rule on, and never the second. The lines above, about a raised `go` line and files that came into the build, have their issues alone.
- **On a branch that lacks commits of `REV`,** only what the branch itself did counts, not what these commits did to the configuration and the baseline.
- **When golyze cannot lint the code before the change with the configuration that it had,** it says so on stderr, and the lines are missing.

**`... in code that this change did not edit`** is about issues that the change caused elsewhere, such as in the callers of a function that it deprecated:

```text
2 findings are in code that this change did not edit (main.go:6, main.go:10): fix them if you can; to accept them as existing findings instead, run this and commit the files that it changes: golyze baseline update
golyze: fail: 2 errors in 1 package; new since origin/main (0 existing not shown)
```

- **What to do:** fix them when you can. Otherwise run the command at the end of the line, which [records](#golyze-baseline-update) them, and the run no longer fails on them.
- **Files that only some builds have:** the command then starts with the settings of the build that has them, such as `GOOS=linux golyze baseline update` for `app_linux.go`. Run it as it is, also on another system: without them it would record nothing there. golyze goes by the build constraints and the names of the files with the issues. For an issue in a file of every build that only one build shows, as when the function is deprecated in `lib_linux.go`, set `GOOS` yourself.
- **Not named:** the issues that the command refuses. These are the ones in code that the change wrote or edited, and code that does not compile. Neither are those in a file that git ignores, since golyze cannot tell whether the change wrote them. The command does record them, and [names the file](#golyze-baseline-update).
- **No line** although there are such issues: when the command would write nothing, as for a package that did not type-check before, or when [no command](#the-command-that-records-old-issues) records only them.
- **More than four places:** the text format names the first three and has the number of the others.

#### The command that records old issues

The `golyze baseline update` in these lines, and in the one about recorded issues that are gone, never records an issue that the run reports in code that the change wrote. Run it as the line has it. After `--new=REV`, it compares with `REV` too, unless that is an earlier commit of the branch itself:

| The run | The command |
|---|---|
| `golyze run --new`, or a `REV` that is the commit it would take | Has no `--base` |
| `--new=REV` with the name of another branch or of a tag, or the hash of the commit where the branch left another one, as in [CI](#pull-requests-in-ci) | Has `--base=REV` |
| `--new=REV` with a commit from before the merge base with the default branch, as after a push to it, or in a repository without a remote | Has `--base=REV` |
| `--new=REV` with another commit of the current branch, such as `HEAD` after a few commits | Has no `--base`, since it would then record what is wrong in the earlier commits of the branch |

In the last case, the command compares with an older commit than the run. It can therefore refuse old issues in code that these earlier commits edited, and the line says how many:

```text
this change makes golyze check more, which shows 2 findings in code from before this change (modernize/any 2); golyze run fails on them until golyze baseline update records them; it can refuse 1 of them, in code that commits since origin/main edited
```

A line ends with `until it is fixed or recorded`, and names no command, when none records only what the line is about:

- **In the last case of the table,** when all of its issues are in such code, or when the command would also record an issue that the run reports in code that the change wrote, such as one that the branch fixed and the change brings back. Fix that one first, and the next run names the command.
- **During a cherry-pick,** when the command compares with `HEAD` and the run does not. Commit first.
- **When the command would write nothing,** as for a package that did not type-check before.

The line about code that the change did not edit is then left out. So is the one about issues that are gone, unless the command still does what that line says.

**`new suppression:`** fails nothing, but a comment without a reason is an issue of [`golyze/suppression-reason`](configuration.md#suppressions). A comment that moved with its code is not new, and neither is one at the end of a line when the same comment left another line of that file. A `//nolint` or `#nosec` hides nothing, so an added one is a new issue of [`golyze/foreign-suppression`](configuration.md#comments-of-other-tools) instead.

**`not checked:`** is about files that the build leaves out by their build constraints or their name (`x_linux.go`, `x_amd64.s`). To check them, run golyze again for a build that has them, such as `GOOS=linux golyze run --new` or `GOFLAGS=-tags=integration golyze run --new`. Without `--new`, it would also report their old issues that are not in the [baseline](#with-a-baseline). A file that this build leaves out too is listed again. Generated files, files in `ignores`, and files that golyze lints in no build, such as those in `vendor`, are not listed.

**`not compared:`** is about a package that did not type-check before the change, imports one that did not parse, or uses what another one declares with a type that does not exist. golyze analyzes no code of such a package, so once it is fixed all of its old issues would look new.

- **Not reported:** the issues in its files, also those that the change did add there.
- **Reported all the same:** issues in a file that the change added, and added comments of other tools ([`golyze/foreign-suppression`](configuration.md#comments-of-other-tools)) unless the package did not parse.
- **After a change of [`builds`](configuration.md#files):** the tags from before the change decide. A package that does not type-check only with the new ones, or that they brought into the build, is compared, so its errors are new.
- **Generated code:** a package also counts as not type-checking when the files that git ignores, which are taken as they are now, no longer fit the old code, as after generated code changed with its callers.
- **When the line is printed:** when there is an issue to compare that is not at `shadow`.
- **Importers:** any other package that imports one with type errors is compared, and can show old issues as new once those are fixed.

**`not compared:` with a file** is about a file that git ignores, as when `app` in `.gitignore`, meant for a binary, also matches `cmd/app/`. git does not have the file as it was before the change, so golyze cannot tell which of its issues are new:

```text
not compared: cmd/app/env.go (git ignores it, by the pattern app in .gitignore:1, so its 1 finding can be new): see golyze run cmd/app/env.go
nothing to compare: no other file differs from HEAD; --new=REV compares with an earlier commit
golyze: pass: 0 findings in 1 package; new since HEAD (0 existing not shown)
```

- **What to do:** run the command at the end of the line, which lists the issues. When git should have the file, correct the pattern or add the file with `git add -f`, and `golyze run --new` compares it.
- **Not named:** a file without an issue that `golyze run` reports, and generated files, also in assembly.
- **More than four files:** the text format names the first three and has the number of the others.

### New issues in JSON

In the `json` format, the new issues are in `Issues` as always. The report also has:

| Field | Holds |
|---|---|
| `Reference` | `Commit` and `Name` of what the run compared with |
| `Existing` | The number of issues not shown |
| `NewSuppressions`, `NotChecked`, `NotCompared` | What the lines of these names say. In `NotCompared`, an entry about a single file that git ignores also has its `Filename` |
| `Recorded` | `Rule` and `Count` of each rule, when the [baseline](configuration.md#old-violations) grew |
| `Behind` | When commits of the revision that the change does not have decide what is listed: their number as `Commits`, the `MergeBase`, and the places of the new issues in code that only they changed as `Findings` |
| `RaisedGo` | `Pos`, `Text` (what follows the position) and `Rules` (a `Rule` and `Count` each) of each raised `go` line that shows old issues, when there is one |
| `IntoBuild` | For each module with old issues that show since files came into the build: the `Files`, `Text` (what follows them) and `Rules` (a `Rule` and `Count` each) |
| `Unrecorded` | For each module and reason with other old issues that `golyze run` reports only since the change: `Text`, which is the line, and `Rules` (a `Rule` and `Count` each) |
| `BroughtBack` | For each commit whose code and entries in the baseline [the change brings back](#reverts-of-a-fix): the `Commit`, the one that changed them as `Until`, and the places of the issues as `Findings` |
| `Unedited` | For each module with issues in code that the change did not edit: their places as `Findings`, and the `Command` that records them |
| `Weaker` | `Pos`, `Text` (what follows the position) and, when it is about one rule, `Rule` of each `weaker:` line, when there is one |

The `nothing to compare:` line goes to stderr. Issues at `shadow` are compared for this format only. When they are the only ones and the code before the change cannot be linted, the run does not fail: they are left out, `NotCompared` lists their directories, and stderr says why.

### Fixes

Many rules offer a fix with a finding. `golyze run --fix` applies the safe ones, and reports the findings that are left:

```console
$ golyze run --fix
a.go:5:12: fixed: use log.Print (local/oldlog)
b.go:9:2: error: unchecked error (local/errcheck)
2 more findings can be fixed with --fix-suggestions
golyze: fail: 1 error in 2 packages
```

`golyze run --fix-suggestions` also applies the ones that may change what the code does, so look at the result. With `--diff`, either flag prints the changes and writes no file:

```console
$ golyze run --fix --diff
--- a/internal/api/client.go
+++ b/internal/api/client.go
@@ -2,6 +2,6 @@
 
 import "encoding/json"
 
-func Encode(v interface{}) ([]byte, error) {
+func Encode(v any) ([]byte, error) {
 	return json.Marshal(v)
 }
golyze: pass: 0 findings in 1 package
```

A rule's fixes are safe or suggestions as a whole. [Which ones are safe](configuration.md#fixes) is built in, and `.golyze.yaml` can change it.

- **Comments:** a fix can delete a comment along with the code that it replaces. A line on stderr gives each one, so that you can write it again. The same goes for the comments of an import that golyze removes because the fixes left it unused. There is none for a comment that the finding is about, such as an outdated `// +build` line.
- **Field order:** golyze leaves out a fix of `govet/fieldalignment` when a literal without field names, such as `limit{3, 1000, 5}`, could give its values to other fields afterwards. That is so when the package has such a literal of the struct, when a file that the build or `ignores` leaves out can have one, and when another package can write one because every field is exported. A line on stderr says which. In the first case, the fix is made once the literal has field names.
- **Advice:** a suggested fix without edits is no fix, and golyze does not print it.
- **Formatting:** a file that `gofmt` accepts stays so, unless `gofmt` would sort another import under a `//golyze:ignore`. One with `\r\n` at the end of every line counts as accepted when only they are in the way, and keeps them. Other files are not reformatted: a fix that adds or removes blank lines keeps the indentation of the code, but the lines that another fix writes can lack theirs. Added lines end as those around them.
- **Writing:** each file is replaced as a whole, and only after golyze made sure that it can write all of them and that none changed while it ran. Otherwise it writes none and exits with code 2. The same goes for a finding from the [cache](#cache) that is about another text of its file, which can happen when a file was replaced by one with the same size and modification time. Run the command again with `--no-cache` then.
- **Exit codes** are those of `golyze run` for the findings that are left: 0 when everything was fixed.

What was fixed comes before the findings, one line each. The position is the one that the finding had when it was fixed, so earlier fixes in the file can have moved it. A fix that a later one undid is not listed. `--max-diagnostics` limits these lines apart from the findings, and the `json` format lists them in `Fixed`, in the form of `Issues`.

In the `text` format, a line before the last one counts those that `--fix` can fix; with `--fix`, those that `--fix-suggestions` can. With `--new`, the line is there only with `--fix`, and counts only the new findings.

With `--diff`:

- **Output:** stdout has the diff and then the [last line](#output-formats), in the `text` form whatever `--format` says. The other lines of `--new` go to stderr, and `--max-diagnostics` does not shorten the diff.
- **As a patch:** `git apply` accepts the last line, so `golyze run --fix --diff | git apply -p1` works in the directory that golyze ran in, and gives the files that `--fix` writes. The files have to be below that directory, so run it at the root of the module, or with `./...` for those below. golyze says so on stderr when one is not.
- **Exit codes** are those of `golyze run` without the flags, since nothing is fixed.

### Fix old findings

With `--recorded`, `--fix` and `--fix-suggestions` also fix what the [baseline](#with-a-baseline) has. Narrow it with `--rules` and paths, and then take what is gone out of the record:

```console
$ golyze run --fix --recorded --rules modernize/any ./api/...
api/api.go:6:15: fixed: any: interface{} can be replaced by any (modernize/any)
to take what was fixed out of the record, run: golyze baseline update './api/...'
golyze: pass: 0 findings in 1 package; only modernize/any
$ golyze baseline update './api/...'
modernize/any: 1 fewer
golyze: pass: the record matches the code
```

`--recorded` does not go with `--new`.

### What is not fixed

golyze fixes the findings at `warning` and `error` that the run would report. It does not fix those that are:

- suppressed, in generated Go files or under `ignores`;
- in the [baseline](#with-a-baseline), unless `--recorded` is there;
- older than the change, with `--new`.

It also leaves out a fix that edits one of these files:

- a generated Go file, or one under `ignores`;
- a file of another package;
- a file that the targets do not name, when the targets are files;
- a file of another module, vendored ones included;
- a file that is a symbolic link, or that one in another package leads to;
- a file of a module that `go.work` names by a symbolic link;
- a file that imports `"C"`.

A line on stderr names the rule, the first places and the reason when golyze leaves out a fix that the flags ask for.

**Renamed declarations.** The baseline counts by declaration. When a fix renames one, the findings that the baseline had for it are not fixed in that run, but are reported from then on, and the next `--fix` fixes them. [`golyze baseline update`](#golyze-baseline-update) keeps them in the baseline.

**Suppressions.** A fix never makes a `//golyze:ignore` cover other code. An import that it adds gets a declaration of its own where the comment would cover it. A fix that cannot keep to this is left out. Its finding stays reported, and golyze does not count it as one that `--fix` can apply. Examples are a fix that:

- removes the code below a comment and leaves the comment;
- rewrites code under a comment and removes code elsewhere in the file, which it could move under the comment.

**Imports.** golyze removes an import that the fixes left unused, and adds one of the standard library that they need. A fix never makes a file import a package twice, which [`staticcheck/ST1019`](rules.md) reports:

- One that would, as when a parameter hides the name of the import that the file has, is left out, and golyze does not count it as one that `--fix` can apply.
- Of two fixes that would do so together, the second waits for the next pass.
- When a fix leaves an import to golyze and the file has that package under another name, golyze adds none, so the fixed code does not type-check and the fix is left out as below.
- Blank imports do not count.

**Fixes that break the code.** When fixes break a package that type-checked before, or a package of the run that imports it, golyze leaves out what is at fault and applies the rest. The findings are reported as usual, and a line on stderr gives the first error that the code has with the fixes:

- **In code that one fix wrote,** that fix is at fault, and the line names the place of its finding.
- **Elsewhere,** it is every fix of the rule at fault in the package, and the line names the rule and the package. Its error is one of that package, or else of one that it imports or that imports it.

A fix that adds a use of a standard library symbol newer than the file's Go version, as the `go` line of `go.mod` or a build constraint sets it, breaks the code too, since that Go release cannot build it. A use that the file already had holds no fix back.

Packages that the run leaves out, because the targets do not name them or the build tags exclude them, are not checked.

### Several passes

The same edit from two fixes, such as an added import, is made once. Of fixes that overlap or touch otherwise, one is applied. golyze then lints the new code and applies what it finds there, ten times at most.

- **When fixes are left after that,** a line on stderr says to run the command again.
- **When fixes undo each other,** as two checks that contradict each other do, golyze stops instead. A line on stderr names their rules, the file and the lines to change by hand, and another run changes nothing there.
- **Each pass reads the configuration too,** so `--config` has to name a file and not a pipe.

### What each rule costs

`golyze run --no-cache --timing` prints what each rule costs to stderr, after the findings:

```text
times for 102 of 102 packages

rule                            cpu    elapsed  saved if off
nilnesserr/nilness-error      121ms      417ms         121ms
govet/printf                   56ms      112ms          56ms
...
219 more (-v lists them)      838ms     1222ms

linter             cpu    elapsed  saved if off
staticcheck      817ms     1117ms        1285ms
govet            301ms      541ms         603ms
...

shared by several rules        cpu    elapsed         rules
buildir                      364ms     1047ms            53
...
```

Only packages that golyze analyzes have times. Results from the [cache](#cache) have none, so the first line says how many packages the times are for, and `--no-cache` analyzes them all. The times include what rules do on dependencies to learn facts about them.

- `cpu` is the CPU time summed over the packages. It includes the goroutines a rule starts, which are sampled every 10ms and so only roughly known when they take less than 100ms.
- `elapsed` is the time from start to end, summed over the packages. A rule that waits, for example for a process or a lock, shows only here. On a busy machine it can be several times `cpu`.
- `saved if off` is the CPU time of the rule and of everything that no other rule needs. What it shares is in the last table instead, and is saved only when every rule that needs it is off. In the table of linters, it is for turning off all rules of the linter.

`saved if off` is an estimate. The time the garbage collector takes for a rule is not in it, and a rule can prepare something that the next one then has to prepare itself. To know, compare the CPU time of two runs, with and without the rule.

A table has the 8 rows with the most `cpu` and the 2 others with the most `elapsed`; `-v` prints them all. With `--new`, the times are those of the run on the working tree, not of the one on the state before the change; with `--fix`, those of the run before the fixes. The output is for people and can change.

## `golyze init`

```console
$ golyze init
Wrote .golyze.yaml, which applies to this module.
To see what the code breaks, run:
  golyze run
To record what you do not fix now, run:
  golyze baseline update
To have an agent look at the repository and propose the rest of the setup, tell it:
  Run `golyze skill get golyze-setup` and follow it to set up golyze in this repository.
Or do it by hand. To have agents lint the Go code that they edit, install the skill for those that you use:
  gh skill install golyze/golyze golyze --agent claude-code   # .claude/skills
  gh skill install golyze/golyze golyze --agent codex         # .agents/skills, which Cursor, Gemini CLI and others read too
```

It writes a `.golyze.yaml` with `golyze:recommended`, and nothing else. It does not lint. What to do about the findings is your decision: fix them, or [record them](#golyze-baseline-update).

| Where it runs | Where it writes |
|---|---|
| In a Go module | The root of the module |
| In a `go.work` workspace, in none of its modules | The directory of the `go.work` |
| Elsewhere, with Go modules below | The current directory |
| Elsewhere, without any | Nothing, and it exits with 2 |

Its output has:

- **The modules that the file applies to,** the first three and the number of all. Modules with a `.golyze.yaml` of their own are not among them, nor are those without Go code, as long as another one has some. In a Git repository, only the modules count that Git tracks or would add, not those in a `node_modules` that Git ignores.
- **The next commands,** in the form that [the layout needs](configuration.md#several-modules): with the target `work` for the modules of a workspace, or a `cd` for one that no workspace has.
- **The pattern, when Git ignores the file.** Other machines, such as CI, run without it then.
- **What to tell an agent** that is to propose [the rest of the setup](#golyze-skill), and the commands that [install the skill](#install-the-skill) by hand.

It overwrites nothing, and writes nothing and exits with 2 where a `.golyze.yaml` applies already, or when there is a `golyze.yaml`, `golyze.yml` or `.golyze.yml`, which golyze does not read. [`golyze baseline update`](#golyze-baseline-update) needs a commit to compare with, so commit the code before you record what it breaks.

## `golyze baseline`

```console
$ golyze baseline
staticcheck/ST1003        1119
staticcheck/SA1019        1090
local/errcheck             139
$ golyze baseline --rules staticcheck/SA1019
service/...   838
common/...    145
tests/...      88
$ golyze baseline --rules staticcheck/SA1019 --findings tests/...
tests/api_test.go:12:2: error: SA1019: "io/ioutil" has been deprecated since Go 1.19 (staticcheck/SA1019)
...
88 recorded findings
```

It lints the module and lists how many [recorded violations](configuration.md#old-violations) are still in the code, most first. With one rule in `--rules`, it lists the directories directly below the module, or below the path that was given. Each is a target for the next command, with the same number: `service/...` for all below the directory, and `service` for the files directly in it.

- **`--findings`** lists the violations themselves, with file, line and message, and last their number. Of a declaration that has more than the record, it lists all, since nothing tells which are old. What the run cannot see, such as the violations of a package that does not type-check, is only counted. The violations where the rule is off or its premise does not hold and those in ignored files are counted apart from that number.
- **To fix them**, [`golyze run --fix --recorded`](#fixes) applies the fixes that the rules offer.

- **Paths**, which mean what they do for [`golyze run`](#targets), and `--rules ID,...` narrow the list. Paths in other modules of a workspace list what those modules have recorded, added up with the rest, also from the root of a workspace without a `go.mod`. `golyze baseline work` adds up all modules of the workspace.
- **The number** of an entry is the smaller one of the record and the code. What no run reports is not in it, and has a row of its own with the recorded number:
  - `(off)`: the rule is off, by `rules`, a preset or an [override](configuration.md#files), in the file of the declaration. [`golyze baseline update --drop-off-rules`](#golyze-baseline-update) drops these from the record. Of a package with a file that does not parse, the rule has to be off in every file of its directory, and the flag keeps the entries until it parses.
  - `(premise)`: the [premise](custom-rules.md#premises) of the rule does not hold for the module, so no run reports the findings. They count again when it does.
  - `(ignored)`: [`ignores`](configuration.md#files) leaves out the file of the declaration, where the rule is not off. Removing the line of `ignores` would bring it back.

```console
$ golyze baseline
errcheck/unchecked-error   139
staticcheck/ST1003          8 (off)
errcheck/unchecked-error    3 (ignored)
```
- **`--config FILE`** uses this configuration for every file, as `golyze run` does.
- **Exit code:** 0, also with nothing left. Code that does not compile, or that golyze could not analyze, is handled as by `golyze baseline update`.

## `golyze baseline update`

```console
$ golyze baseline update
pay/pay.go:58:41: error: ST1005: error strings should not be capitalized (staticcheck/ST1005)
	not recorded, since the code is new or edited since origin/main
	next: fix the code, or add a //golyze:ignore comment with a reason
staticcheck/ST1005: 2 more, 1 fewer
local/errcheck: no recorded violations left
golyze: fail: 1 finding was not recorded
```

It makes the [record of existing violations](configuration.md#old-violations) match the code of the module that the current directory is in or, with [targets](#targets), of what they name. Commit the files in `.golyze/baseline/` that it changes. It compares with the code before the change, which it finds as [`golyze run --new`](#only-what-a-change-added) does:

- **It records** the issues at `error` and `warning` that are above the record and not in new code. That covers a rule that was turned on, an upgrade of golyze that finds more, an API that became deprecated, and a function that was renamed or moved, also to another file.
- **It lowers** the numbers of the declarations that the change edited, removed or moved, and those that the change itself recorded. When no Go or assembly file differs from the code before, it lowers those of the whole module. Elsewhere, a number stays when the record had it before the change too. The last line then says how many of them are too high: `golyze: pass: recorded what the change did; 1 recorded finding is gone from other code`. There is nothing to do about them on that branch. The file of a rule without violations goes, and so does one of a `local/` rule that does not exist.
- **It refuses** a violation in new code, also when it would fit in the recorded number. Code that [a revert](#reverts-of-a-fix) brings back with its entries is not new. It writes the rest, lists what it refused, with the revision that it compared with, and exits with 1. When that is the merge base with the default branch and your change started from another commit, as on a release branch, pass that commit with `--base`: what the release branch added before is old code then.
- **It keeps** what the commits of the branch have recorded, as on a release branch with code of its own, while the code is as it was in the last commit that changed the record of the rule. Commit what `--base` recorded before the next update without it: the record alone does not show who wrote an entry, so the update takes out one that no commit has, and says so: `1 taken out that was not committed`.
- **It drops** the entries of a directory that has its own `go.mod` now. The module there has a record of its own.

A violation is in new code when the code before the change did not have it, and the change wrote or edited the declaration or import that it is in. An old violation stays old when its line is edited. A function that was renamed or moved, with the same text or most of its lines, brings its violations along, except those on lines that the change also rewrote. A violation that it did not have under its old name is in new code.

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

  During a `git cherry-pick`, the numbers are those of `HEAD`, since the branch that takes the commit can have a record of its own.

  When the change is the revert of a fix, the entries that it brings back have to be [written by hand](#reverts-of-a-fix), as the output says.

  Resolve conflicts in the code first. With targets or `--rules`, or without the code before the change, as in a shallow clone, it exits with 2 and writes nothing.
- **Comments for other linters:** when it records more findings of `golyze/foreign-suppression` than before, it names the option [`allow`](configuration.md#comments-of-other-tools). A repository that keeps the other linter lists its comments there, or each new one fails `golyze run`.
- **Files that git ignores:** when git ignores a file of the record that the command wrote, as with `local/` in `.gitignore` for the rules of your own, the output names it, with the pattern and its place. It will not be committed, so other machines, such as CI, report its findings.
- **Code that git ignores:** golyze cannot tell whether the change wrote what is in such a file, so it records its issues instead of refusing them. When it records more of a file than before, it names the file, unless that is generated. Look at the issues with the command at the end of the line, and fix those that are new:

  ```text
  not compared: cmd/app/env.go (git ignores it, by the pattern app in .gitignore:1, so the 2 findings recorded in it now can be new): see golyze baseline --findings cmd/app/env.go
  ```
- **What the run cannot see keeps its number:** rules that are off or whose [premise](custom-rules.md#premises) does not hold, packages that do not type-check and those that import them, files that are ignored or generated, functions in files that the build leaves out, such as `x_linux.go` on macOS, and code that git tracks but that is not checked out, as in a sparse checkout. `golyze run` does not call such code gone either.
- **A rule that this golyze does not have** keeps its file, since a newer version may have recorded it, and an older one cannot tell that from a rule that golyze removed. The output names the version and the file. If golyze removed the rule, delete the file. When the file is in the conflict of a merge, the command exits with 2 and writes nothing: use a version that has the rule, or remove the file with `git rm`.

  ```text
  golyze/scanner-err-in-loop: kept 1 recorded finding, since golyze v0.0.9 has no such rule; only if golyze removed the rule, delete .golyze/baseline/golyze/scanner-err-in-loop.yaml
  ```
- **`--drop-off-rules`** is for a rule that is meant to stay off somewhere, such as with an override for code that nobody will change. It drops the entries that [`golyze baseline`](#golyze-baseline) counts as `(off)`, and the line of the rule says how many. With the override below, the rule is finished once the rest is fixed:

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
- **One run sees one build.** If CI also lints for another OS or with other build tags, run the command there too, or with `GOOS=...` or `GOFLAGS=-tags=...`. An issue that only another build finds in a file they share is lowered away. When the build leaves out Go or assembly files, the last line has their number:

  ```text
  not checked: internal/cpu/cpu_linux.go (excluded by its build constraints)
  next: where golyze checks another build too, as CI may do, run this command there, or here with GOOS=linux, unless it already ran for that build on this code: once for each build is enough, but after a run that takes findings out of the record, run it once more for the other builds
  golyze: pass: the record matches the code of this build, which leaves out 14 Go files
  ```

  The `not checked:` line names such files that the change added or edited, and those of a package of which the command lowered the record. When the change edited a `.golyze.yaml`, or the command recorded more than before, as after a rule was turned on, it is about all of them, and has their number and the first three. Not counted are generated files and those in `ignores`, files with nothing but imports, such as a `tools.go`, and files that no build of this Go release has, such as those with `//go:build ignore`. An assembly file (`.s`) counts when it has a function and a rule that reads it is on: `govet/asmdecl`, `govet/framepointer` or a Go rule. The `not checked:` line names one that the change added or edited, but not for a lower number of Go code in its package.

  golyze does not know which builds the command ran for, so a later run can print the lines again. Once for each build is enough, unless a run takes findings out of the record. Another build may still have them, so run the command once more for the other builds after it. The `next:` line of such a run says so: `also if it ran for that build before: this run took out findings that another build may still have`. The run may also print no `next:` line, as when its build leaves out no Go file, and the other builds need another run all the same.

  This does not end when each of two builds finds something that the other one does not in the same file, such as a function that only `x_linux.go` calls and one that only `x_windows.go` calls. Each update then takes out what the other one recorded. When you see that, do what the `next:` line says for it: write [`//golyze:ignore`](configuration.md#suppressions) with a reason at such a finding, or move its code to a file of its build. Where `golyze/unused-suppression` is on, only the second one helps, and the line names no other: the build without the finding would report the comment.
- **A finding outside the module** cannot be recorded: a record has only the findings in the files of its module. That is one in a dependency that a target names, such as `example.com/dep`, or one that a [Go rule](custom-rules.md#analyzers) reports in the standard library or another module. With targets, it lists those that `golyze run` of the same packages reports. The command writes the rest, lists these with why, and exits with 1.
- **Syntax and type errors** are not recorded. golyze prints them, writes the rest and exits with 1. Fix them and run it again, because they hide other issues of their packages.
- **Without the code before the change**, as outside git or in a shallow clone, it still lowers the numbers of the whole module. When there is something to record, it writes nothing and exits with 2.
- **A package that did not type-check before the change** has no old violations to compare with, so the command may [write nothing and exit with 2](#packages-that-did-not-type-check).
- **After a violation was pushed to the default branch**, it is old, and the command records it: golyze cannot tell it from one that an upgrade found. `golyze run` fails until then, and the diff shows the higher number.
- **Running it again** changes nothing.

It exits with 2 and writes nothing for wrong usage or configuration, a baseline that it cannot read or that changed in the meantime, and code that it could not analyze.

### Packages that did not type-check

In a package that did not type-check before the change, golyze cannot tell whether a violation above the record is new or old when it is in a declaration or import that the change wrote or edited, in a file that was there before.

- **With such a violation**, the command writes nothing and exits with 2, also when the change did not write the violation itself.
- **Without one**, it records as usual, for example the violations of a rule that was turned on in declarations that the change did not touch.
- **In a file that the change added**, a violation is refused as elsewhere.

To record in such a package:

1. Commit what makes it type-check.
2. Run `golyze baseline update --base <commit> ./pkg` with that package as the target. Without the target, this would also record what earlier commits of the branch wrote in other packages.
3. Run the command again without `--base`.
4. Check the diff. What earlier commits of the branch wrote in this package, in files that were there before, is recorded too.

## `golyze config show`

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

## `golyze config schema`

It prints on stdout a JSON Schema (draft 7) of `.golyze.yaml`, with each built-in rule, its description and its options with their types and defaults, and the presets. It reads no file, so the output depends only on the golyze you run. `local/` IDs are accepted without a check. How to use it: [Editor completion](configuration.md#editor-completion).

The schema and golyze reject the same unknown keys, unknown built-in rules, and unknown options and wrong types of a rule that is on, with these differences:

- It checks the options of a rule that is `off` too, which golyze does not.
- It looks no deeper than the type of an option that is a map or a list, and does not check what a text holds, such as a regular expression.
- It accepts any option of a `local/` rule, and does not look for the rule.
- It rejects some values that golyze takes by chance, such as `true` or a number for an option that is a list of words, or a number for a path in `ignores`.

## `golyze lsp`

```sh
golyze lsp
```

A language server for editors, on stdin and stdout. It shows the findings of `golyze run` next to a language server for Go, such as gopls, with unsaved files as they are in the editor. It also offers their [fixes](#fixes). [Editors](editors.md) has the configuration for Neovim and VS Code.

**Trust.** golyze checks a module only when it lies in a directory that the editor's settings for the server name in `initializationOptions`:

```json
{ "trusted": ["/home/me/src/my-project"] }
```

The paths are absolute, and a symbolic link counts as the directory that it leads to. In a module that is not trusted, golyze starts no process, and says once how to trust it when a `.golyze.yaml` applies.

> [!WARNING]
> Name the repositories that you trust, and not the directory that you clone everything into. Checking a module, and making a fix in it, can run code: the [Go rules](custom-rules.md#analyzers) of the repository, also those of a `.golyze.yaml` above the trusted directory, and the C compiler for packages that use cgo.

**When it checks.** golyze checks the whole module that a file is in, as `golyze run` does in the root of the module. A new check ends the one that runs. It starts:

- when a file is opened or saved;
- when a `.go` or `.s` file, `go.mod`, `go.work`, `.golyze.yaml` or a file below `.golyze` changes on disk, or a directory with such files is renamed, moved or deleted, if the editor reports that;
- when a configuration that [`extends`](configuration.md) leads to changes, or a file below the `.golyze` beside it, also when it lies elsewhere. This checks the modules that read it. On disk, golyze sees one with another name than `.golyze.yaml` when it ends in `.yaml` or `.yml`.

golyze asks the editor to watch its workspace, and, outside of it, the directories that the last check read: those of configurations, such as a `.golyze.yaml` above the module, of a `go.work` above it, and of the modules that the `go.work` uses or that `replace` takes from a directory. An editor that cannot watch outside of its workspace (`relativePatternSupport` in the protocol) reports no change there, and golyze then sees it when a file of the module is opened or saved. So does a new `.golyze.yaml` in a directory above that no check has read.

A module where no Go file has a `.golyze.yaml` in its directory or above is not checked.

**Several modules.** When a `.go` or `.s` file or `go.mod` of a module changes, golyze then checks the modules that have an open file and depend on that module, directly or not. That goes for the modules of a `go.work` workspace, by a requirement in `go.mod` or by an import, and for a module that `replace` in `go.mod` or `go.work` takes from a directory, by a requirement.

- They are checked one at a time, after the module of the changed file, each trusted as above.
- A module that depends on it and has no open file is not checked, and its findings are removed.

**What it shows.** `error` findings as errors and `warning` findings as warnings, with the message. It underlines from the start of a finding to its [end](#positions-in-json), and no further than the first line, so that a finding about a loop does not underline its body. Without an end, it underlines the name or number at the start. It leaves out:

- findings that a comment or the [baseline](configuration.md#old-violations) hides, and those at `shadow`;
- `golyze/typecheck` and `golyze/syntax`, which the language server for Go shows.

**While code does not compile.** golyze cannot analyze a package that does not compile, nor those that import it. The editor keeps their last findings, moved with their lines, until golyze can analyze them again, and says how many packages that are. A finding goes away when its line is changed or removed. One that was fixed elsewhere stays until then.

**Fixes.** golyze offers code actions, and changes nothing on its own:

- **Quick fix** (`quickfix`): the fix of one finding, as `golyze run` makes it, with the imports that it needs. A safe one is marked as preferred. The title of any other ends in "(suggestion)", and it may change what the code does. golyze lints the module with the fix once you choose it. If a package would not compile any more, the text stays as it is and the editor shows why.
- **All safe fixes of a file** (`source.fixAll.golyze`): what `golyze run --fix` changes for the findings of the file. golyze first checks the text that the editor has, so an editor can ask for it before each save. When another file changes meanwhile, such as one that the editor saves at the same time, golyze makes the fixes again from the new text. [Editors](editors.md) shows how to turn that on.
- **Comments:** when a fix that golyze offers this way [deletes a comment](#fixes), the editor shows a message with it, so that you can write it again. The message names up to three, and the log of the language server has all. It comes with the answer to the editor, so also when the editor then does not apply the edit.

Findings stay on their lines while a file is edited, also when it is edited while golyze checks it. A result for an older text, an edit that moves a finding, and an edit that removes the line of one send them again on the lines of the current text, without those on lines that were changed or removed, which come back with the next check. A rewrite of the line of a finding in place sends nothing.

A quick fix is not always there:

- **After an edit** there is none until the next check, also after an edit in another module that the check reads. The same goes for the findings that stay while code does not compile.
- **In a file with unsaved changes**, golyze does not remove unused rule IDs from `//golyze:ignore` comments, because a few rules look at the path of a file and find nothing in unsaved text.
- **The editor** has to support code action literals, and for quick fixes also `codeAction/resolve` for the edit.

**Comments that keep a finding.** Below its fix, a finding has the quick fix `Add //golyze:ignore <rule>`, which adds a [suppression](configuration.md#suppressions) for that rule. It is never marked as preferred and is not part of `source.fixAll.golyze`, so golyze suppresses nothing that you did not choose.

- **Place:** the comment goes at the end of the line. Where another comment or a string over several lines is in the way, it goes on a line of its own above the code, and then covers [more than that line](configuration.md#suppressions). A file that `gofmt` accepts stays so.
- **Reason:** golyze adds none, and `golyze/suppression-reason` reports the comment until you write one. In an editor that supports snippets in edits (`snippetEditSupport` in the protocol), the cursor is where the reason goes.
- **An existing `//golyze:ignore`** is left as it is. Another rule gets a comment of its own, with its own reason.
- **After an edit,** the action is still there for the findings that the editor shows, unlike a fix. The finding goes away with the next check, or, when the package does not compile, once it does.

It is not offered:

- for the rules about these comments, such as `golyze/suppression-reason`, which cannot be suppressed;
- outside of Go files, in a file with a syntax error, and in one with `//line` directives, where a finding can be shown on another line than its own;
- where no comment on a line covers the finding, such as on a comment above the `package` clause or at the end of a block. Use `//golyze:ignore-file` there.

**When something is wrong.** If golyze cannot check a module, for example because of a mistake in `.golyze.yaml`, the findings stay as they were and the editor shows the reason once. It also shows which rule failed in which package. The log of the language server has the details, and every check with its time.

## `golyze skill`

```console
$ golyze skill list
golyze-rule	Turn a convention of the repository into a golyze rule. Use when asked to write or improve a lint rule, or to find what a linter could check in AGENTS.md or CLAUDE.md.
golyze-setup	Set up golyze in a repository. Use when asked to set up, add or adopt golyze, or to finish a setup that golyze init started.
golyze	Lint Go code with golyze and fix what it reports. Use after editing Go files, and before adding a suppression comment or changing .golyze.yaml.
$ golyze skill get golyze
```

A skill tells a coding agent how to work with golyze. It is part of the binary, so it describes the version that is installed. `golyze skill get` prints it as Markdown in the [Agent Skills](https://agentskills.io) format.

- **`golyze`** covers which command to run after an edit, how to read the findings, and what to do when one cannot be fixed. It has the agent ask you before it adds a suppression, records a baseline or weakens a rule.
- **`golyze-rule`** covers [rules of your own](custom-rules.md). The agent looks for conventions in `AGENTS.md` and `CLAUDE.md` that a linter can check, and proposes them. The rules you agree to it writes, tests and adds at `shadow`, and it asks you before one goes to `warning` or `error`.
- **`golyze-setup`** covers setting golyze up in a repository. The agent runs [`golyze init`](#golyze-init) and looks at the findings, the other linters, how the repository installs its tools, and its files for agents. Then it proposes in one message what to fix and record, the option [`allow`](configuration.md#comments-of-other-tools), golyze for the team and CI, the skill to install, and a line for `AGENTS.md`. It writes nothing but `.golyze.yaml` before you answer.

Both commands work in any directory and without network access. An unknown name exits with code 2 and lists the skills.

### Install the skill

Agents find a skill in a directory of the repository. The one to install there is short: it says when to use golyze, and has the agent run `golyze skill get golyze`. [`gh skill`](https://cli.github.com/manual/gh_skill), in GitHub CLI 2.90.0 or later, installs it, once for each directory that your agents read:

```sh
gh skill install golyze/golyze golyze --agent claude-code   # .claude/skills
gh skill install golyze/golyze golyze --agent codex         # .agents/skills, which Cursor, Gemini CLI and others read too
```

- **To update it,** run `gh skill update golyze`. It seldom changes, since the instructions are part of golyze.
- **For all your repositories,** add `--scope user`. The agent uses golyze only in those with a `.golyze.yaml`, or when you ask it to set golyze up.
- **Without `gh`,** run `npx skills add golyze/golyze`, which finds the same skill.
- **A skill that an earlier `golyze init` wrote** keeps working, but `gh skill update` skips it, because it does not say where it came from. Install it once more with `--force` to have it updated from then on.

Where golyze is not installed, the agent tells you that the code was not linted. It does not install golyze by itself.

The skill `golyze` names the other two. To start with one of them, tell the agent to run `golyze skill get golyze-setup` or `golyze skill get golyze-rule`, and to follow it.

## Output formats

`golyze run` prints the same for people and coding agents. `--format` takes:

- **`text`** (the default): a line for each issue, also for several on one line of code, with the location, the level, the message and the rule. The outcome is the last line.

  ```text
  token/token.go:13:9: error: do not call time.Now; use clock.Now so tests can control time (local/no_time_now)
  golyze: fail: 1 error in 4 packages
  ```

  A message of several lines is on one line. What belongs to an issue follows on indented lines: another place that a built-in rule refers to, as in `line 6: other import of "strings"`, or why `golyze baseline update` did not record it. It is part of the issue, so it is not counted, and a comment that suppresses the issue removes it too. The command to run, if there is one, stands at the end, so it can be pasted.
- **`json`**: every issue, including those of rules at the `shadow` level, with messages as the rules give them, what belongs to an issue in its `Note`, and the outcome in `Outcome`. A finding at `shadow` that golyze [cannot show](#golyze-rule-sample) is not among them.

Issues and the outcome go to stdout, and errors to stderr.

### Positions in JSON

An issue has its start in `Pos` (`Filename`, `Line` and `Column`) and, when its rule gives one, its end in `End` (`Line` and `Column`), which is the first byte after the finding. Lines and columns count from 1, and **columns count bytes**, not characters: in `é := f()`, the column of `f` is 7.

`End` is left out when the rule gives none, and when golyze cannot place it:

- it is in another file because of a `//line` directive;
- a `//line` directive without a column leaves the column unknown or puts the end before the start;
- in a file that uses cgo, the finding holds code that cgo rewrote, such as a use of `C`.

### Names in the text

In the `text` format and in the other text of the commands, names and other text from the repository are printed without quotes, so a file name has one spelling and can be copied.

- **Escapes:** only control characters, invisible format characters such as the bidirectional marks, line and paragraph separators, and bytes that are not UTF-8 are written as in Go, such as `\x1b`, `\u202e` and `\xff`. The other characters stay as they are, wide spaces included.
- **Quotes:** a glob that a message quotes, such as `ignores "…"`, and a quoted entry of `extends` or of the baseline keep their quotes and are escaped inside them in the same way.
- **A `weaker:` line** quotes only a glob, or the directory after `from`, that is empty or has a space, a quote or an escaped character, and writes `\` as `\\` and `"` as `\"` inside the quotes.
- **Other formats:** `json`, the patch of [`--diff`](#fixes) and commands that are there to paste into a shell quote names by their own rules.

### The outcome

The last line of `golyze run` says how it ended. When it is missing, the output was cut or lost.

```text
golyze: fail: 48 errors, 31 warnings in 3 packages
golyze: fail: 1 error in 1 package; not analyzed because of errors: 1 package (a)
golyze: pass: 0 findings in 1 package; not linted: 1 other module (sub)
golyze: pass: nothing to lint: README.md is not a Go file
golyze: fail: 1 error in 1 package; only modernize/any
golyze: error: the run did not finish
```

- **`pass`, `fail` and `error`** stand for the [exit codes](#exit-codes) 0, 1 and 2.
- **The counts** are of the issues at `error` and `warning` and of the linted package directories.
- **What follows** says what is not listed or linted: `only ...` for the rules of [`--rules`](#only-some-rules), `59 not shown` after `--max-diagnostics`, the issues that [`--new`](#only-what-a-change-added) or a [baseline](#with-a-baseline) leave out, the packages that were [not analyzed](#code-that-does-not-compile) because of errors, the [other modules and the directories that go cannot import](#what-a-run-leaves-out), and `not all code could be analyzed` when golyze lints only a part.

A wrong flag, such as one that golyze does not have, prints the usage and no outcome.

`Outcome` in the JSON report has the same:

| Field | Meaning |
|---|---|
| `Result` | `pass`, `fail` or `error` |
| `Rules` | The rules of [`--rules`](#only-some-rules) |
| `Shadow` | Those of `Rules` at the `shadow` level |
| `Errors`, `Warnings` | The number of issues at each level, also those that are not listed |
| `Packages` | The number of linted package directories |
| `NotShown` | The issues that `--max-diagnostics` left out |
| `NotAnalyzed` | `Dir` of each package that errors in the code kept the rules from running on. `TestsOnly` is `true` when that is so only for its tests |
| `OtherModules` | The directories of the modules that are not linted |
| `ChangedModules` | With `--new`, those of `OtherModules` that the change has a file in |
| `Unimportable` | The directories that go cannot import and that are not linted |
| `NothingToLint` | `Filename` and `Reason` of each named file, when no package is linted |
| `Incomplete` | `true` when not all that was asked for was done, so issues can be missing |

## Exit codes

All commands use the same codes. For `golyze run`:

| Code | Meaning |
|---|---|
| 0 | Done: no issue at the `error` level, apart from those in the [baseline](configuration.md#old-violations) |
| 1 | A fault in what was checked: at least one issue at the `error` level, or code that does not parse or type-check |
| 2 | golyze could not do what it was asked, and the message says why: an unknown flag, rule ID or option, a target that matches nothing, a `GOOS` and `GOARCH` that Go does not have together, a [rule of the repository](custom-rules.md) that does not build, or code that could not be analyzed, such as with a directory or Go file that go cannot read. That is one without permission, a link that leads nowhere, or a file with a malformed `//go:build` line, also when `ignores` names it. It also means [code that needs a newer Go](#code-that-needs-a-newer-go) than golyze was built with |

A run that could analyze only part of the code exits with 2 even when it lists issues.

With `golyze run --deny-warnings`, an issue at the `warning` level also exits with 1, so CI can fail on warnings without a second configuration. The output is the same, and `warning` issues keep their level. Issues at the `shadow` level still do not count, and the other exit codes stay the same.

### Code that needs a newer Go

golyze parses and type-checks code with the Go that it was built with, which cannot read all of a later release. `golyze run` then exits with 2, reports no findings, and names what it cannot do, when:

- the `go` line of a module of the run, or the build constraint of one of its files, asks for a later release than golyze was built with;
- the installed Go is of a later release, and a package of its standard library that the run needs does not parse or type-check. Much of a newer standard library can still be read, so a module with the `toolchain` line of a newer release is linted as long as nothing it imports is out of reach.

Install a golyze built with that Go, or build golyze with it. For the standard library, you can also run golyze with the Go it has, such as with `GOTOOLCHAIN=go1.27.5`. With [Go rules](custom-rules.md#analyzers), golyze builds them outside your module, where its `go` and `toolchain` lines do not count. So the message says to set the `go` line in the `go.mod` of the rules, which has golyze build them again with that Go.

## Cache

Results are kept in `golyze` under the user cache directory (`~/Library/Caches` on macOS, `~/.cache` on Linux). Set `GOLYZE_CACHE` to move it, for example to a directory your CI saves between runs. A relative path starts at the current directory. It can be inside the module: the go command and golyze take nothing in it for a package. Saving the cache helps the most with rules written in Go: the binary that golyze builds with them is kept there too, also with `--no-cache`.

golyze checks a package that uses cgo again when a header that the C compiler read for it changes or is gone, also one outside the package directory. Some changes can go unnoticed:

- **A change that cgo now fails on**, such as a removed header, while go's build cache still has cgo's output from before it. golyze takes that output, as `go vet` does; `go clean -cache` ends that.
- **A header of the compiler, the C library or an SDK**, also after `go clean -cache`, and one under `/usr/include` that a named one includes, such as `pcap/pcap.h` through `<pcap.h>`. `--no-cache` reads the headers as they are.
- **A header that is added** where the compiler now finds it before the one it read, as with the go command. `--no-cache` reads no stored output.

golyze removes old entries by itself:

- **Results, binaries, cgo's output and the copies that `--new` makes** go when no run has used them for five days. `golyze run` looks for them once a day, at its end. It spends about a hundredth of a second on that, or a tenth of the time of a run that took more than 0.3 seconds, so a large cache takes several runs. With `--no-cache` it does not look.
- **Binaries with Go rules**, of about 60 MB each, also go when a new one is stored and there are more than ten. The ten used last stay, and those that a run is using.

- **The compiled packages of a release**, about 340 MB, which [a build of Go rules](custom-rules.md#build-from-compiled-packages) can unpack into `objects`, go when no build has used them for five days. Leave the directory out of a cache that CI saves if its size matters more than the download.

A run without changes only uses the result of the last run. After five days of such runs, the next edit can therefore take as long as a first run.

A stored result or output of cgo that is damaged, as by a fault of the disk, counts as missing: the run computes it again. golyze does not check the larger things that it stores, the binaries with Go rules (`worker`), the compiled packages of a release (`objects`) and the copies that `--new` makes (`changed`). Delete these directories if you suspect such a fault.

Runs can share the cache at the same time: what one removed, another computes or builds again. golyze removes only its own files, so other files in the directory that `GOLYZE_CACHE` names stay.

`--new` keeps a copy of the repository there, in `changed`, for each working tree it has run in, and a second one where an ignored file may have broken the old code. A copy has the files as they were before the change, and the ignored files that the build reads or read before the change, such as generated code.

> [!WARNING]
> Leave `changed` out of a cache that others can read. Files that a git filter such as git-crypt decrypts are decrypted in the copy too.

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
- **What is counted:** issues at `error` and `warning`. Syntax and type errors are left out, and so are the rules about golyze's own comments and configuration, such as `golyze/suppression-reason`.
- **A finding stays open** while it is there, also when `--new` no longer shows it after a merge, and:
  - while its package does not type-check;
  - in a run that did not look for it: with another `--config`, for another build, on another branch, or when a rule failed. On a new branch, golyze first has to find it there again;
  - when its function is gone and an old finding on the same line of another function can be it under a new name.
- **[`--rules`](#only-some-rules) and targets** only narrow what is shown, so a run with them still notes that a finding is gone.
- **After 30 days** in which no run has found it, a finding is dropped without an outcome.

**Where:** `golyze` in `$XDG_STATE_HOME`, or `~/.local/state/golyze`, and `~/Library/Application Support/golyze` on macOS. `GOLYZE_STATE` names another directory, and a relative path starts at the current directory. It has a directory for each module path, which all checkouts of the module on the machine share:

- `outcomes.json` has the totals above, for each rule.
- `open-<checkout>.json` has the findings of one checkout that are still open: the package, declaration, rule, file and line, the commit and branch, short hashes of the line, of up to five lines on each side and of the rule's settings, how many runs showed it, and the day of the last run that found it.

The second file holds no source code. The hash of a line has 16 bits. Many texts share one, but someone who can read the file can still check a short list of guesses at a password in the line.

When golyze cannot write there, the run goes on as if it could, and `-v` says why. To delete the numbers, remove the directory of the module or the whole `golyze` directory. The next run starts from nothing. To keep none, set `GOLYZE_STATE` to a path that is not a directory, such as `/dev/null`.

See [Command line in the design doc](design.md#command-line) for the reasoning behind the names and flags.
