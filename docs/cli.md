# Command line

```sh
golyze <command> [flags] [arguments]
```

Flags can come before, between or after the arguments of a command. After `--`, everything is an argument, and `-` on its own is one too, as is `-:6`. An unknown flag, or an argument a command does not take, is a usage error.

`golyze --help` lists the commands, and `golyze <command> --help` prints the flags of one. `golyze help <command>` does the same.

| Command | What it does |
|---|---|
| `golyze run [paths]` | Lint. Without paths, `./...` |
| `golyze rule list` | List every built-in rule with a one-line description. `(recommended)` marks those in `golyze:recommended` |
| `golyze rule new <name>` | Write a [rule in Go](custom-rules.md#write-one) to start from, with a test |
| [`golyze rule add <package>[@version] ...`](#golyze-rule-add) | Add published analyzers to the rules of the repository |
| `golyze rule test [rule.yaml...]` | Run the examples in pattern rules, and compare what their fixes make of them |
| `golyze rule try <rule.yaml> <file.go>` | Print where a pattern rule matches in one file, and the fixed code |
| `golyze rule ast <file.go>[:line]` | Print the syntax tree with types and object names |
| `golyze rule rename <old> <new>` | Give a rule of the repository another ID, everywhere the repository names it |
| [`golyze rule sample <rule>`](#golyze-rule-sample) | Print the findings of a rule to read, to judge whether it is right |
| [`golyze rule stats [<rule>]`](#golyze-rule-stats) | Print what is known about the usefulness of each rule, and name those that are often not useful |
| [`golyze rule demote`](#golyze-rule-demote) | Lower style rules that are often judged not useful from `error` to `warning` |
| [`golyze feedback <rule> <file>:<line>`](#golyze-feedback) | Record whether a finding was useful |
| `golyze approve '<entry>' --reason "..."` | Approve one new suppression comment |
| `golyze baseline record [paths]` | Record the violations that exist, so that `golyze run` reports only what exceeds them |
| `golyze baseline move '<old entry>' '<new entry>'` | Carry the record of a function that was renamed or moved over to its new name |
| `golyze baseline compact` | Lower the recorded numbers to what is left in the code |
| `golyze version` | Print the version |
| `golyze explain <rule or linter>` | What a rule checks, what to do instead, its options and its level |
| `golyze config show <file>` | The configuration in effect for a file, and where each value comes from |
| `golyze config schema` | Print a JSON Schema of `golyze.yaml` for editors |
| [`golyze init`](#golyze-init) | Set golyze up in a module: `golyze.yaml`, the instructions for agents, and the record of what is there |
| [`golyze lsp`](#golyze-lsp) | Show the findings in an editor, as a language server on stdin and stdout |
| `golyze skill list` | List the [instructions for agents](#golyze-skill) |
| `golyze skill get <name>` | Print instructions for agents that match the installed version |

## `golyze explain`

```sh
golyze explain staticcheck/SA4006   # one rule
golyze explain staticcheck          # the rules of a linter, as golyze rule list lists them
```

It takes any rule ID that can appear in a finding: built-in rules, the repository's pattern rules and Go rules, and golyze's own, such as `golyze/typecheck`. It prints, leaving out what a rule does not have:

- the description, and the URL of the rule's documentation;
- for a rule of the repository, what to do instead, and for a pattern rule its pattern, fix, conditions and examples;
- the options with their types and defaults;
- the level in `golyze:recommended` and whether that leaves the rule out of test files, and the level in the current directory with the line that sets it, and the `overrides` that change it, or whether `--fix` applies the fix of a pattern rule, for some files;
- the [premise](custom-rules.md#premises) of a rule that has one, with what the `go.mod` of the current directory's module has when it does not hold, as `config show` prints it;
- whether the rule is about style, so that [`golyze rule demote`](#golyze-rule-demote) can lower it;
- for a rule of the repository, where it is defined.

`local`, or a `local/` name that no pattern rule defines, builds the Go rule modules and runs them first, also when no Go rule is on. This [runs code of the repository](custom-rules.md#analyzers). `--config FILE` reads another configuration, as for `golyze run`. An unknown name exits with code 2 and suggests the nearest one.

It describes the rule that the configuration of the current directory sees. When a [`golyze.yaml` below it](configuration.md#several-configurations) has a rule of its own with this ID, which a run from here applies to the files there, stderr names the command that explains that one:

```console
$ golyze explain local/no-now
golyze: unknown rule "local/no-now"
golyze: configurations below have their own rule with this ID:
  (cd 'svc' && golyze explain local/no-now)
```

The exit code stays the same. With `--config`, golyze does not look below.

## `golyze rule try`

```console
$ golyze rule try .golyze/rules/r.yaml net/n.go
net/n.go:6:2: No.
```

Each match has the file, line and column, as `golyze run` names them (a `//line` directive is not followed here), and the [fixed code](custom-rules.md#fixes) when the rule has a `fix`. When there is no match, it says so:

```console
$ golyze rule try .golyze/rules/r.yaml net/o.go
local/r matches nothing in net/o.go
```

It exits with 0 with and without matches, since a match is what the author of a rule looks for. It exits with 2 when the rule or the file cannot be read.

## `golyze rule ast`

```sh
golyze rule ast a.go      # the whole file
golyze rule ast a.go:6    # the statement or declaration at line 6
golyze rule ast -         # code from standard input
```

It prints what a pattern rule sees, for writing one:

```console
$ golyze rule ast a.go:6
6:2   ExprStmt
6:2     CallExpr              error
6:2       SelectorExpr        func(name string) error   object: os.Remove
6:2         Ident os
6:5         Ident Remove      func(name string) error   object: os.Remove
6:12      BasicLit "x"        string
```

Each line has the position, the syntax node and, for an expression, its type. A name that refers to a function, method, type, variable or constant also has the spelling that `object: { in: [...] }` takes, such as `(net/http.Client).Do`, unless a function declares it, as a local variable or a parameter.

With a line, it prints the innermost statement or declaration that contains the line. A statement in the header of another one, such as the `err := f()` of an `if`, is printed with that one.

The file is checked together with its package, so the names are those that `golyze run` matches. Code that does not type-check is printed without the types that are missing. A file that go does not build as part of a package, for example one excluded by a build constraint, is checked alone, and golyze says so on standard error. Code from standard input, or a file without a `package` clause, is checked alone, as the [examples of a rule](custom-rules.md#pattern-rules) are.

The only setting of `golyze.yaml` that `rule ast` and `rule try` use is its build tags.

A file that cannot be read or parsed, or a line with no statement or declaration, exits with code 2.

## `golyze init`

```console
$ golyze init
Wrote golyze.yaml.
Wrote .claude/skills/golyze/SKILL.md.
Wrote .agents/skills/golyze/SKILL.md.
Added a line to AGENTS.md.
Recorded 3 findings and 1 suppression and 1 configuration in .golyze/approvals/4afdbb5773c7.yaml, which golyze run leaves out from now on.
```

Run it in a Go module to set golyze up there. It asks nothing, so an agent can run it too, but it [records](configuration.md#old-violations) what is in the code, which is a decision to ask the user about.

| File | Where | Content |
|---|---|---|
| `golyze.yaml` | The module's root | `extends: [golyze:recommended]` |
| `.claude/skills/golyze/SKILL.md`, `.agents/skills/golyze/SKILL.md` | The repository's root | A short text that has the agent run [`golyze skill get golyze`](#golyze-skill). It is the same in every version of golyze |
| `AGENTS.md` | The repository's root | One line for agents without skills. The file is created when there is none |

The repository's root is that of the Git working tree, or the module's root without one.

Then golyze lints the module and records the findings, the suppression comments, the configuration and what [your own rules](custom-rules.md) detect, as [`golyze baseline record`](#golyze-baseline-record) does, so that `golyze run` passes right after it. Commit the files with `.golyze/`.

It records nothing when a record says something about the module already: one in its `.golyze/`, one of a directory above it in the repository, or one below it in a directory of its packages or on the way to one, such as one left where a `go.mod` was removed. A record above the repository counts too when it holds a configuration. So it is in a module nested in one that has a record. It records nothing either when it would have to record rules of another module or of no module, rules behind a symbolic link, or rules that have a record beside them already. Rules that a record accepts as they are need no new one and do not stop it. It then writes the other files, and `golyze run` reports what nobody approved. With such a record in its `.golyze/` or above it, `golyze init` does not lint, so it writes them also when the code does not compile.

In another module of the repository, `golyze init` writes a `golyze.yaml` and the record, since the other files are there. It names the modules below the current one that have no record of their own, since `golyze run` reports [`golyze/missing-baseline`](configuration.md#approving-weaker-configuration) when it lints one.

- **It overwrites nothing.** When `golyze.yaml` or a skill file with other content exists, it writes nothing.
- **It writes nothing through a symbolic link.** When `AGENTS.md` or a skill's directory is one, it leaves it and says what to add. A skill directory that links to the other one needs nothing.
- **A golangci-lint configuration** such as `.golangci.yml` changes nothing: golyze does not read it, and leaves it as it is.

Exit code 2 means that it is not in a Go module, that a file is in the way or cannot be written, that golyze cannot read the configuration or the record, or that the code does not compile or could not be analyzed. Nothing is written then.

## `golyze rule add`

```sh
golyze rule add github.com/kisielk/errcheck/errcheck
golyze rule add github.com/gostaticanalysis/nilerr@v0.1.2
```

It takes the import paths of packages with a [`go/analysis`](https://pkg.go.dev/golang.org/x/tools/go/analysis) analyzer and adds those to [the Go module in `.golyze/rules/`](custom-rules.md#use-a-published-one), which it creates when there is none. It then prints the lines that turn the rules on at `shadow`, as one block to paste, and does not edit `golyze.yaml`.

- **Version:** without one, it is the newest, as for `go get`. For an analyzer that is there already, golyze adds nothing and names the command that changes the version.
- **Network:** it needs what `go get` needs, and uses the module cache of the `go` command.
- **Code:** it runs none of the package's code.
- **Exit code:** 0 when all analyzers were added. Otherwise 2: golyze adds those that it can and gives the reason for each of the others on stderr. The package offers no analyzer, more than one, or one that needs arguments, or the rules do not build with it.

golyze has no list of linters to choose from. An unknown name in `golyze.yaml` says so and points here.

## `golyze rule rename`

```console
$ golyze rule rename local/no-time-now local/use-clock
renamed local/no-time-now to local/use-clock in 4 files
.golyze/rules/no-time-now.yaml -> .golyze/rules/use-clock.yaml
.golyze/approvals/2b8e04d6c1f3.yaml
golyze.yaml
internal/api/handler.go
```

It gives a [rule of your own](custom-rules.md) another ID and changes nothing else, so `golyze run` finds the same as before:

- **The rule:** the file of a pattern rule gets the new name. For a Go rule, change the `Name` of the analyzer first. golyze then builds the rules to read their names, and does the rest.
- **Configurations:** the `golyze.yaml` next to the rule and every file in the repository that extends it, whatever its name, `overrides` included. Comments and formatting stay.
- **Suppressions:** `//golyze:ignore` and `//golyze:ignore-file` comments in the files under those configurations, also in files that the build leaves out. `//nolint` comments stay.
- **Judgments:** those that [`golyze feedback`](#golyze-feedback) recorded go on counting under the new ID.
- **Baselines:** each one that covers a configuration with the rule gets an approval file, to commit with the rest. The numbers stay, and [`golyze baseline compact`](#golyze-baseline-compact) folds the file in. Other changes to the rule or its level still need [an approval](configuration.md#changes-to-your-own-rules).

Another rule with the same ID, in a module that does not see this one, is left alone. When you lint with `--config FILE`, pass it here too: golyze then finds the rule with that configuration, and rewrites the comments of all files that no `golyze.yaml` with another such rule applies to. What the baseline has for the other files counts for that other rule, so `golyze run --config FILE` reports it again.

It writes all files or none, and nothing outside the repository or through a symbolic link. It exits with code 2 and changes nothing when:

- one of the IDs does not start with `local/`: built-in rules keep the names that golyze gives them;
- a pattern rule has no file for the old ID, or the Go rules have no analyzer with the new `Name`, or still one with the old;
- the rule is a Go rule and the new name is no Go identifier, such as `no-quit`, which its analyzer [cannot have](custom-rules.md#analyzers);
- the baseline has the Go rules and more than the text after `Name` changed in them, so that the analyzer could be another rule, or nothing names the old ID of a Go rule;
- the new ID is taken, by a rule, a configuration, a comment or a baseline of the repository, also of a rule that is gone. That an analyzer had the new `Name` before, golyze only knows from a baseline that has the rules;
- a baseline of the repository has Go rules that changed since without an approval, or that are gone, since the new ID could be taken there;
- one of the IDs is the old name of a rule renamed before: run `golyze baseline compact` first;
- a configuration cannot be read, or names the rule in a way that golyze cannot edit, such as a YAML alias;
- the directory is in no git repository.

When a file cannot be written or changed in between, it exits with code 2 and puts back what it wrote.

Give the old ID to another rule only in a later change: within one, `golyze run --new` takes the one rule for the other.

The command reads the configurations as they are. Undo a temporary change of one first: when it does not have the rule at the rename, `golyze run` reports what its baseline has once the rule is back.

A `golyze.yaml` that is added after the rename, or on another branch, can have something in the baseline under the old ID, also for packages that were there before. golyze then exits with code 2 until the file with `renames` tells whether that was for the renamed rule or for another one. The message has both lines to choose from. An agent has to ask the user which one it is.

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

- **It takes findings from the code as it is**, in the whole module, at any level, `shadow` included, and also those that the [baseline](configuration.md#old-violations) allows. A finding under a suppression comment, in a file of `ignores` or in generated code is not one. A rule reports one finding for each line here.
- **It picks 30.** When all 30 are right, the share of wrong ones is below 10% with 95% confidence. A rule with fewer findings lists all.
- **The choice depends only on the code of each finding**: its line, the declaration that the line is in, and which one it is of several with the same line there. Running it again gives the same findings, also after lines moved or another file changed.
- **A finding with a judgment that still [counts](#golyze-feedback) is marked.**
- **It names on stderr what it cannot show**: a finding of a Go rule at `shadow` [without a position in a Go file](custom-rules.md#analyzers), with its package. `golyze run` leaves it out without a message, and fails once the rule is at `warning` or `error`. The other findings are listed, and the exit code stays 0.
- It takes `--config FILE` as `golyze run` does, and runs [Go rules](custom-rules.md#analyzers) as `golyze run` does. It exits with code 2 when the rule is off for every file, or about golyze's comments or configuration.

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

`code` is the line of the finding, by which golyze finds it again. Read the file before you commit it when the line can hold a secret, as for a rule about hardcoded credentials. When several findings in one declaration have the same line, `nth` and `of` say which it is. Once one of them is added or removed, a judgment marks only the finding at its line number, if there is one, which after a removed line can be another of them.

| Flag | Meaning |
|---|---|
| `--useful` | The finding is worth fixing |
| `--not-useful` | It is not. Needs `--reason` |
| `--reason TEXT` | Why |
| `--config FILE` | Use this configuration for every file, as `golyze run` does |

- **A person or an agent** can run it, also for a finding that [`golyze rule sample`](#golyze-rule-sample) did not pick: `sampled` tells the two apart.
- **It needs no approval**, since it changes neither the result of a run nor what the baseline allows. Nothing is sent anywhere.
- **Each judgment is a new file** with a random name, so two pull requests never conflict.
- **A judgment counts as long as the rule detects the same.** It no longer does when, for a rule of the repository, the pattern or the source of its Go rules changes (not its `message`, `hint`, `examples` or `style`), when the options in `golyze.yaml` for the file change, or when the rule is turned off for the file. Such a file can be deleted. For a built-in rule the file has the golyze version instead of `detects`, and an upgrade does not end the judgment. [`golyze rule rename`](#golyze-rule-rename) keeps judgments.
- A place without a finding of the rule exits with code 2 and writes nothing.

To request a [code owner's review](configuration.md#approving-new-suppressions) for `.golyze/` without one for each judgment, follow its line in `CODEOWNERS` with one that names no owner:

```text
.golyze/               @your-org/lint-owners
**/.golyze/feedback/
```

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

It lints the module and lists the rules that have a finding, a suppression or a judgment that counts.

| Column | Meaning |
|---|---|
| `level` | The highest level of the rule in a linted file |
| `findings` | The findings in the code as it is, as [`golyze rule sample`](#golyze-rule-sample) takes them |
| `judged` | The findings with a judgment that still [counts](#golyze-feedback) and that `golyze rule sample` had picked, also those fixed or suppressed since |
| `not useful` | Those of `judged` with a judgment that they are not. `too few` below 30 judged, unless every finding of the rule is judged, golyze can show all of them, and all of the module compiles |
| `suppressed` | The [suppression comments](configuration.md#suppressions) that cover a finding of the rule, at every level |
| `other reports` | The findings that were only judged although `golyze rule sample` had not picked them. Findings reported on their own are mostly bad ones, so they change no share |

- **A rule is named** when more than 10% of its judged findings are not useful, and meets the bar when less than 10% are. Only the judgments decide that, but a rule with a finding that golyze [cannot show](#golyze-rule-sample) never meets it. Such a finding is named on stderr.
- **`golyze rule stats <rule>`** also prints the reasons given for `not useful`. They say how to narrow the rule.
- **The second table** has [what `golyze run --new` noted](#outcomes-of-findings) on this machine about all checkouts of the module, with the findings still `open` in any of them. It is left out where nothing was noted, as in CI.
- `--format json` prints the same numbers, and also how many findings ended as `rule-changed`.
- `--config FILE` is that of `golyze run`. The exit code is 0 whatever the numbers are, and 2 for wrong usage or code that cannot be analyzed.

## `golyze rule demote`

```console
$ golyze rule demote
staticcheck/ST1005: error -> warning (9 of 31 judged findings are not useful)
  golyze.yaml:14
  .golyze/approvals/c81f02a94b7d.yaml
```

It lowers a style rule from `error` to `warning` when people keep judging it as not useful, and writes the [approval](configuration.md#approving-weaker-configuration) for that. [Lowering rules that are not useful](configuration.md#lowering-rules-that-are-not-useful) has a scheduled job that runs it and opens a pull request.

- **When:** at least 30 [judgments](#golyze-feedback) of findings that `golyze rule sample` picked count and are committed, and more than 10% of them are not useful. `golyze rule stats` has the same numbers, but counts judgments before they are committed. How often a rule fires or is fixed plays no role.
- **Only style rules.** `golyze explain` says whether a rule is one, and [a rule of your own](custom-rules.md#style-rules) needs a mark that is approved. Any other rule with such numbers is named and stays as it is.
- **What it changes:** each entry that has the rule at `error`, also in `overrides` and in a file that `extends` names. When a preset sets the level for all files, it adds an entry to `golyze.yaml`. It turns no rule off.
- **What it cannot change**, it names with the line, and the rule stays at `error` everywhere: an entry outside the module, behind a symbolic link, or that uses a YAML alias, and a rule that `golyze:recommended` sets for all files but tests, for which the entry and an override have to be written by hand.
- **A nested module** that uses the same `golyze.yaml` gets the lower level too. When it has a record of its own, `golyze run` reports the change there until a person approves it.
- **The approval is only for what it lowered.** A change of the same rule that was not approved before stays so. In a module without a [record](configuration.md#set-it-up) it writes none.
- It does not commit. An agent asks the user before it runs the command.
- `--config FILE` is that of `golyze run`. The exit code is 0 also when there is nothing to lower, and 2 for wrong usage, outside a git repository, or for code that cannot be analyzed. Nothing is written then.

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
| `--config FILE` | Use this configuration for every file instead of the `golyze.yaml` [nearest to each](configuration.md#several-configurations) |
| `--no-cache` | Neither read nor write results in the [cache](#cache) |
| `-j N` | Parallelism. The default is the number of CPUs |
| `-v` | Print the time of each phase to stderr |
| `--timing` | Print [what each rule costs](#what-each-rule-costs) to stderr. With `-v`, every rule |
| `--deny-warnings` | Exit with 1 for an issue at the `warning` level too. See [Exit codes](#exit-codes) |
| `--new[=REV]` | Report only what was added since the merge base with the default branch, or since `REV` |
| `--rules ID,...` | Report and fix only [what these rules find](#only-some-rules) |
| `--fix` | Apply the safe [fixes](#fixes), and report what is left |
| `--fix-suggestions` | The same for the safe fixes and the suggestions |
| `--diff` | With one of these two flags, print what the fixes change as a unified diff instead of the findings, and write no file |

When the type check of a package, or a rule on it, has not returned after 10 seconds, `golyze run` says so on standard error and keeps waiting. It sets no time limit:

```text
golyze: the type check has been running on example.com/shop/token for 10s
```

The type checker of Go does not end on some invalid code, such as `unsafe.Sizeof` of a generic type that contains itself with a growing type argument, and `go build` does not end on it either. Fix the code of the named package, then run golyze again.

### Targets

A target is a path, with or without `./`. Several can be given together:

| Target | What it means |
|---|---|
| `internal/db/a.go` | That file |
| `internal/db` | The package in that directory |
| `internal/...` | The packages in that directory and below it. As for the go command, `...` stands for any text, so `a/.../b` and `exam...` work too |
| `example.com/m/internal/db` | An import path of the module, which works only where no such path exists |

A path wins over a package of the same name: with a directory `net`, `golyze run net/...` lints that directory and not the packages of the standard library, and in the module `app` with a directory `app`, `app/...` is the directory. When that directory has no packages, the error says which path to use for the import path. A target that starts with `...` names no directory, so it is matched against import paths, as the go command does.

For a file, golyze loads the file's whole package and reports the issues of that file only, so names declared in its other files resolve. What the file breaks elsewhere, such as a caller in another package, is not reported. When the package does not type-check, golyze reports those errors even where they are in another of its files, since they keep the named file from being checked. A package can also use what another one declares with a type that does not exist, and have no error of its own, or only false ones that come from the missing type. golyze does not analyze it either, and reports that instead, at the first such use, with the package to fix. When the package has errors of its own too, golyze reports only those. A use in a generated file or a file in `ignores` is taken only when the package has no other, so that the package is not left out silently. Nothing is reported when `ignores` matches all of its files.

Most rules cannot run on a package that does not compile, that imports one that did not parse, or that uses what another one declares with a type that does not exist. The last line names those packages, since more issues can appear in them once the errors are fixed, and the exit code does not change:

```console
$ golyze run
a/b.go:4:9: error: cannot use "s" (untyped string constant) as int value in return statement (golyze/typecheck)
golyze: fail: 1 error in 1 package; not analyzed because of errors: 1 package (a)
```

It says `tests of a` when the errors leave out only test files, such as those of the package `a_test`. A package whose files are all in `ignores` is not named. Of more than three, the line has the number and the first three, and the `json` format has all of them in [`NotAnalyzed`](#the-outcome).

An import cycle is a `golyze/typecheck` issue at each import of the cycle in the targets, with the packages in order. When all of those packages are outside the targets, for example in a module that `replace` takes from a directory, the issue is at the import in a target that leads to them.

What the go command refuses to build is a `golyze/typecheck` issue with the go command's message: an import that it cannot build, such as of a module that `go.mod` does not require, at each place that imports it, and in a target the import of a program or of an internal package, or a `//go:embed` pattern that matches no file. go names one of those last three in a package at a time.

When the C compiler or cgo fails on a package, for example because a C header is not installed, golyze reports what it says as a `golyze/typecheck` issue. cgo stops at the first file that fails, so an error in another file of the package can show up once that one is fixed. It does not analyze that package, nor one that uses its C types or constants, or a constant, or a variable declared without a type, that comes from the size of such a type, and lints the others. Every run tries again, so nothing is left in the cache once the header is there. When `pkg-config --cflags` fails, or the go command refuses a flag that a `#cgo` line or pkg-config gives to the C compiler, golyze lints nothing and exits with 2.

An error in a `.c` file, a library that is missing, a `pkg-config --libs` that fails and a refused flag for the linker or the C++ compiler are not reported, because the Go code can be checked without them. It cannot when only the go command may run cgo on the package, which is the case with `CGO_CFLAGS_DISALLOW` or `CGO_CPPFLAGS_DISALLOW`, and with a flag that `CGO_CFLAGS_ALLOW` or `CGO_CPPFLAGS_ALLOW` permits. The go command also builds the C code, so such an error is then one of the package, and a refused flag or a failure of pkg-config ends the run.

A named file that is ignored, generated, excluded from the build, part of a Go rule under `.golyze/rules` or not a Go file is not linted, and the run exits 0, so a hook can pass every file it edited. A named file in `testdata`, or in another directory that `./...` skips, is linted together with its directory, so leave fixtures out in the hook when they are not to compile. When nothing is left to lint, the [last line](#output-formats) says why:

```console
$ golyze run README.md
golyze: pass: nothing to lint: README.md is not a Go file
```

`golyze run` checks one build, or those in [`builds`](configuration.md#builds). A file that none of them includes, for example after a `//go:build` line was added to it, is not linted, and only `golyze run --new` says so for a file that the change touches.

A module below the current one is not linted either. After a target with `...`, such as the default `./...`, the last line names the modules that the target would cover without their `go.mod`, and the exit code does not change:

```console
$ golyze run
golyze: pass: 0 findings in 1 package; not linted: 1 other module (sub)
```

It names none in `testdata`, `vendor`, a directory that starts with `.` or `_`, or one that an `ignore` directive leaves out. Of more than three, it has the number and the first three. A path that does not exist, or that has no packages, such as `empty/...`, is a usage error (exit code 2). So is one that go cannot load from the current module, such as a file or directory of a nested module: run golyze in that module. The message says what to type instead where golyze can tell.

go cannot import a package from a directory whose name cannot be in an import path, such as one with a space, `[` or a letter outside of ASCII, and golyze cannot lint it. After a target with `...`, the last line names these directories too, apart from those without a file to lint, and the exit code does not change:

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

### With a baseline

When the module has a [baseline](configuration.md#old-violations), the issues it holds are not shown and do not change the exit code. The last line then says how many there are:

```console
$ golyze run
api/client.go:31:11: error: unchecked error (local/errcheck)
golyze: fail: 1 error in 12 packages; 2949 in the baseline not shown
```

- **Above the recorded number**, golyze shows all issues of that rule in that declaration, since it cannot tell which one is new.
- **After a rename**, the issues of the function are above the number for its new name. When a recorded declaration of the package is gone, golyze prints the [`golyze baseline move`](#golyze-baseline-move) command that may be needed. With `--format json` or `--fix --diff`, it goes to stderr.
- **Fixing an issue never fails a run.** Until the next [`golyze baseline compact`](#golyze-baseline-compact), another issue of the same rule in the same declaration passes too, except with `--new`.
- **With files or packages as targets**, only the issues in them are judged and counted in the last line.
- **`json`** has the number in `InBaseline`, which is left out when it is 0.
- **`--new`** leaves out only what the same change adds to the baseline, as described [below](#only-what-a-change-added).
- **A baseline that cannot be read** exits with code 2 and names the file. So does one with a symbolic link.

### Rules that are not needed

A rule whose [premise](custom-rules.md#premises) does not hold in a module reports nothing there, and `golyze run` says so on stderr, also with `--new` and `--fix --diff`. The exit code does not change. The `json` format lists the same in `NotNeeded`, which is left out when there is none; `Removable` tells whether the line proposes removing the rule. `--new` judges the premise for the code before the change by the current `go.mod` too, as it judges it by the current configuration, so a change that makes a premise hold, such as a new requirement, adds no findings of unchanged code.

### Only some rules

`--rules` takes rule IDs, separated by commas, to look at and fix one rule at a time:

```console
$ golyze run --rules modernize/any
p.go:4:8: error: any: interface{} can be replaced by any (modernize/any)
golyze: fail: 1 error in 1 package; only modernize/any
$ golyze run --rules modernize/any --fix-suggestions
```

- Only issues of these rules are listed, fixed and counted for the exit code. Their levels, options, `overrides`, suppressions and [baseline](#with-a-baseline) stay those of `golyze.yaml`. It works together with [`--new`](#only-what-a-change-added).
- The other rules are left out before golyze keeps one issue per line, so an issue that another rule hides in a full run is listed and fixed. They still run, so that their comments are not reported as unused.
- It turns no rule on. An unknown ID, or a rule that is off for every linted file, is an error with exit code 2. When nothing is left to lint, only an unknown ID that does not start with `local/` is one. To tell whether a `local/` ID is a Go rule that is off, golyze builds and runs the repository's [Go rules](custom-rules.md#analyzers).
- A rule at `shadow` is no error. Its issues are only in the `json` format, and the last line says `(at shadow)`.
- Syntax and type errors are still reported, since the rules cannot run on such a package.

### Only what a change added

`golyze run --new` reports only the issues that a change added. The change is the difference between the working tree, uncommitted and untracked files included, and the merge base with the default branch of the remote. `--new=REV` compares with the revision `REV` itself. The default branch is the one that `git remote set-head` or `git clone` recorded for the remote, and without a record `main` or else `master`. A clone by `actions/checkout` has no record, so with another default branch run `git remote set-head origin --auto` first. golyze does not ask the remote. The remote is `origin`, the only one, or the one that the current branch follows. The `=` is needed: a word after `--new` is a [target](#targets). When that word names a revision, golyze exits with code 2 and says how to write it, also when a path has the same name: `--new=release` compares with the revision, and `./release` lints the path.

```console
$ golyze run --new
internal/ghrepo/list.go:18:15: error: unchecked error (local/errcheck)
cmd/list.go:42:9: error: unchecked error (local/errcheck)
weaker: golyze.yaml:7: staticcheck/SA4006 went from error to off in pay/**
new suppression: internal/api/client.go:77: //golyze:ignore local/errcheck
not checked: internal/db/db_integration_test.go (excluded by its build constraints)
not compared: pkg/a (does not type-check at origin/main)
golyze: fail: 2 errors in 31 packages; new since origin/main (1925 existing not shown)
```

golyze lints the whole module before and after the change, so it also reports an issue that the change caused in a file it did not touch. Targets, as in `golyze run --new internal/...`, only narrow what is reported.

- **What is not new:** an issue that was on the same line, one with the same message elsewhere in the same file, and one that moved with its code to another file. Numbers in messages are ignored, so a function that was already too complex and got worse is not reported. An old `//nolint` is not new either when other issues are under it now.
- **Configuration:** both sides use the current ones. A file as it was before the change gets the `golyze.yaml` that is now [nearest](configuration.md#several-configurations) to its place, and a package that the change moved gets the one that is nearest to its new place. The old violations of a rule that the change turns on, in a nested file too, are not new.
- **Baseline:** an issue that the change added is left out when the same change also records it, with `golyze baseline record`. The last line then counts it: `golyze: pass: 0 findings in 31 packages; new since origin/main (1925 existing and 1 newly in the baseline not shown)`. Room that the baseline had before does not count, such as after a fix on the default branch, and neither does what `golyze baseline move` carries over. A change that also compacts can have its recorded issues reported, since the numbers it lowers are taken off. `golyze baseline record` records nothing in such room, so fix the issue or [suppress](configuration.md#suppressions) it. When the change added more of an entry than it records, all of them are reported. Room does count when the change renames a rule and compacts, and also edits the rule, or for a Go rule anything in its module, or gives its old ID to another one, since golyze then cannot tell that it is the same rule.
- **When [cgo fails](#targets)** on a package in the current code, that counts as new, also when it failed before the change. The reason is often the machine, such as a header that is not installed, and golyze would otherwise leave the package unchecked in every run without failing.
- **The [last line](#output-formats)** says what the run compared with, also when nothing is new.
- **Exit codes** are those of `golyze run` and count only what is new. With `--deny-warnings`, a new issue at the `warning` level exits with 1, and an old one does not. When a rule fails on a package of the module, golyze exits with 2 even if the targets leave that package out.
- **No reference:** golyze exits with code 2 when git has no merge base, as in a checkout with depth 1. In GitHub Actions, set `fetch-depth: 0` for `actions/checkout`, or pass `--new=REV`.
- **Submodules** are not compared: both sides use the files that are checked out.
- **On your machine,** golyze notes [how the findings ended](#outcomes-of-findings) that it showed.

Before the last line, golyze says what the issues alone do not show. None of these lines changes the exit code, and targets narrow all but the first two as they narrow the issues.

- **`nothing to compare:`** no file differs from the revision, so the run could not have found anything new, whatever the last commits added. That is so after a push to the default branch, where the merge base is the commit itself: to check those commits, name an earlier one with `--new=REV`. The files are those that git tracks or would add, and submodules are left out. Their clean filters do not run, so a tree with a file that needs one, such as one in Git LFS, can get no line although it has no change.

  ```text
  nothing to compare: no file differs from origin/main; --new=REV compares with an earlier commit
  golyze: pass: 0 findings in 31 packages; new since origin/main (2 existing not shown)
  ```

- **`weaker:`** something that makes golyze check less than before the change, so that the reviewer sees it. Targets and `--rules` do not narrow this list. It has a line for each of these:
  - a rule with a lower level, in `rules` or in an override: `golyze.yaml:7: staticcheck/SA4006 went from error to off in pay/**`;
  - an entry that is gone from `extends`, with the number of rules that it leaves lower: `golyze:recommended is no longer extended: 147 rules are off, 2 went to warning`;
  - a glob in `ignores`, or an `ignore` directive in `go.mod`: `user/** is ignored`;
  - a `golyze.yaml` below another one that is new, and one that is gone: `pay has a configuration of its own: golyze.yaml does not apply there`;
  - a nested `go.mod` that is new: `tools is a module of its own: a run in this module does not check it`;
  - a rule of your own, at `warning` or `error`, that [detects something else](custom-rules.md), or whose premise changed: `local/no-exit detects something else than before`.

  golyze compares the files as git has them before the change with those of the working tree. An equivalent rewrite, a rule of your own that was only renamed, and what an upgrade of golyze changed in a preset are not listed. Options, `builds` and fixes are not compared. The first `golyze.yaml` of a module lists nothing. When golyze cannot read the configuration from before the change, it says so on stderr and lists nothing. What `golyze/weakened-config` or `golyze/missing-baseline` reports as an issue is not listed again.
- **`new suppression:`** a `//golyze:ignore` or `//golyze:ignore-file` comment that the change added. A `//nolint` or `#nosec` hides nothing, so an added one is a new issue of [`golyze/foreign-suppression`](configuration.md#comments-of-other-tools) instead. A comment that moved with its code is not new, and neither is one at the end of a line when the same comment left another line of that file. The line fails nothing. Where [`golyze/new-suppression`](configuration.md#approving-new-suppressions) is on, a comment that is not approved is also an issue, and that one fails the run. One that nobody had approved before the change is an old issue, also after a rename. [`golyze/weakened-config`](configuration.md#approving-weaker-configuration) and `golyze/missing-baseline` are new issues when the `golyze.yaml` and `.golyze/` from before the change did not give them.
- **`not checked:`** a Go file that the change added or edited and that the build leaves out, by its build constraints or its name (`x_linux.go`). Run golyze again with `GOFLAGS=-tags=...` or `GOOS=...` to check it. Generated files and files in `ignores` are not listed.
- **`not compared:`** a package that did not type-check before the change, imports one that did not parse, or uses what another one declares with a type that does not exist. golyze analyzes no code of such a package, so once it is fixed all of its old issues would look new. None of the issues in its files are reported, also none that the change did add there; issues in a file that the change added are, and so are added comments of other tools ([`golyze/foreign-suppression`](configuration.md#comments-of-other-tools)) unless the package did not parse. A package also counts as not type-checking when the files that git ignores, which are taken as they are now, no longer fit the old code, as after generated code changed with its callers. The line is printed when there is an issue to compare that is not at `shadow`. Any other package that imports one with type errors is compared, and can show old issues as new once those are fixed.

In the `json` format, the new issues are in `Issues` as always, next to `Reference` (`Commit` and `Name`), `Existing` (the number of issues not shown), `InBaseline` (that of the issues that the change recorded in the [baseline](configuration.md#old-violations)), `NewSuppressions`, `NotChecked` and `NotCompared`. `Weaker` is there when something got weaker, a list of objects with `Pos`, `Text` (what follows the position) and `Rule` when it is about one rule. Issues at `shadow` are compared for this format only. When they are the only ones and the code before the change cannot be linted, the run does not fail. They are left out, `NotCompared` lists their directories, and stderr says why. The `nothing to compare:` line goes to stderr.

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

A rule's fixes are safe or suggestions as a whole. [Which ones are safe](configuration.md#fixes) is built in, or in the file of a pattern rule, and `golyze.yaml` can change it.

- **Which findings:** those at `warning` and `error` that the run would report. Findings that are suppressed, in generated files or under `ignores` are not fixed, and neither are those in the [baseline](#with-a-baseline) or, with `--new`, those that existed before. A fix that also edits such a file, a file of another package or, when the targets are files, one that they do not name, is left out. So is one for a file of another module, vendored ones included, for a file that is a symbolic link or that one in another package leads to, and for a module that `go.work` names by a symbolic link, and any for a file that imports `"C"`.
- **Left out:** a line on stderr names the rule, the first places and the reason when golyze leaves out a fix that the flags ask for.
- **Comments:** a fix can delete a comment along with the code that it replaces. A line on stderr gives each one, so that you can write it again.
- **Renamed declarations:** the baseline counts by declaration. When a fix renames one, the findings that the baseline had for it are not fixed in that run, but are reported from then on, and the next `--fix` fixes them. golyze prints the `golyze baseline move` commands that keep them in the baseline.
- **Suppressions:** a fix never makes a `//golyze:ignore` cover other code. An import that it adds gets a declaration of its own where the comment would cover it. A fix that cannot keep to this, such as one that removes the code below a comment and leaves the comment, is left out. So is one that rewrites code under a comment and removes code elsewhere in the file, which it could move under the comment. The findings stay reported, and golyze does not count such a fix as one that `--fix` can apply.
- **Hints** are no fixes, and golyze never applies them.
- **Repeated:** the same edit from two fixes, such as an added import, is made once. Of fixes that overlap or touch otherwise, one is applied. golyze then lints the new code and applies what it finds there, ten times at most. When fixes are left after that, a line on stderr says to run the command again. When fixes undo each other, as two checks that contradict each other do, golyze stops instead: a line on stderr names their rules, the file and the lines to change by hand, and another run changes nothing there. Each time reads the configuration too, so `--config` has to name a file and not a pipe.
- **Imports:** golyze removes an import that the fixes left unused, and adds one of the standard library that they need.
- **The code still compiles:** when fixes break a package that type-checked before, or a package of the run that imports it, golyze drops the fixes of the rule at fault there and applies those of the others. A line on stderr names the rule, the package and the first error that the code has with the fixes, and the findings are reported as usual. Packages that the run leaves out, because the targets do not name them or the build tags exclude them, are not checked.
- **Formatting:** a file that `gofmt` accepts stays so, unless `gofmt` would sort another import under a `//golyze:ignore`. One with `\r\n` at the end of every line counts as accepted when only they are in the way, and keeps them. Other files are not reformatted: a fix that adds or removes blank lines keeps the indentation of the code, but the lines that another fix writes can lack theirs. Added lines end as those around them.
- **Writing:** each file is replaced as a whole, and only after golyze made sure that it can write all of them and that none changed while it ran. Otherwise it writes none and exits with code 2.
- **Exit codes** are those of `golyze run` for the findings that are left: 0 when everything was fixed.

What was fixed comes before the findings, one line each. The position is the one that the finding had when it was fixed, so earlier fixes in the file can have moved it. A fix that a later one undid is not listed. `--max-diagnostics` limits these lines apart from the findings, and the `json` format lists them in `Fixed`, in the form of `Issues`.

In the `text` format, a line before the last one counts those that `--fix` can fix; with `--fix`, those that `--fix-suggestions` can. It is left out with `--new`.

With `--diff`:

- **Output:** stdout has the diff and then the [last line](#output-formats), in the `text` form whatever `--format` says. `git apply` accepts the line, so `golyze run --fix --diff | git apply -p1` works in the directory that golyze ran in, and gives the files that `--fix` writes. The files have to be below that directory; golyze says so on stderr when one is not. The other lines of `--new` go to stderr, and `--max-diagnostics` does not shorten the diff.
- **Exit codes** are those of `golyze run` without the flags, since nothing is fixed.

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

## `golyze approve`

Where [`golyze/new-suppression`](configuration.md#approving-new-suppressions) is on, `golyze run` fails on a suppression comment that is not approved, and prints the command that approves it:

```console
$ golyze run
internal/db/client.go:42:18: error: this suppression is not approved (golyze/new-suppression)
	next: fix the code; if it cannot be fixed, ask the user, and after they agree run:
	      golyze approve 'internal/db:(*Client).Close:local/errcheck' --reason 'best-effort cleanup'
golyze: fail: 1 error in 12 packages
$ golyze approve 'internal/db:(*Client).Close:local/errcheck' --reason 'best-effort cleanup'
approved internal/db:(*Client).Close:local/errcheck in .golyze/approvals/93733556431d.yaml
```

The new file says what is approved, where it is and why. Commit it with the comment. An agent asks the user before it runs the command.

A [weaker configuration](configuration.md#approving-weaker-configuration), which `golyze/weakened-config` reports, is approved the same way:

```console
$ golyze approve 'golyze.yaml:local/errcheck' --reason 'too many findings in generated clients'
approved golyze.yaml:local/errcheck in .golyze/approvals/1c5be20a7f94.yaml
```

So is a [change to a rule of the repository](configuration.md#changes-to-your-own-rules), with the ID of the rule, or `local/*.go` for its Go rules:

```console
$ golyze approve 'local/no-time-now' --reason 'the clock package may call it'
approved local/no-time-now in .golyze/approvals/5d07c4b19e2a.yaml
```

| Flag | Meaning |
|---|---|
| `--reason TEXT` | Why the finding or the change stays, for the reviewer. Required. The command that golyze prints has the reason from the comment, or `'...'` to fill in |
| `--config FILE` | Use this configuration for every file, as `golyze run` does |

- **One call approves one comment**, or one of several rule IDs in it. When the entry has more that are not approved, golyze says how many.
- **It works anywhere in the module**, and lints the package of the entry. For a configuration or a rule it lints nothing. A rule needs no `go.mod`: golyze takes the nearest `.golyze/rules/` that has it.
- **For a rule, one call approves all of it** as it is now, for every module that uses it.
- **With a new `golyze.yaml`**, golyze also records its new rules. For rules in another directory that is a file of its own, which golyze names.
- **For a configuration, one call approves one change** as it is now: a rule in some files, a glob of `ignores`, or a file that is new or gone. A change that `golyze.yaml` does not have cannot be approved ahead.
- **Violations** cannot be approved.

It exits with 2 and writes nothing when the entry has nothing without an approval, or when the reason is missing.

## `golyze baseline record`

```console
$ golyze baseline record
recorded 2949 findings in .golyze/approvals/7f3a9c2e51d0.yaml
$ golyze run
golyze: pass: 0 findings in 12 packages; 2949 in the baseline not shown
```

It lints like `golyze run` and records the issues at the `error` and `warning` levels that the [baseline](configuration.md#old-violations) does not hold yet, in one new file for each module. Commit that file. The number can be higher than that of `golyze run`, which shows one issue per line.

| Flag | Meaning |
|---|---|
| `--rules ID,...` | Record only the issues of these rules, for example after turning one on. For the ID of a Go rule that is off for the linted files, or an unknown `local/` ID, golyze builds and runs the repository's [Go rules](custom-rules.md#analyzers) to look it up |
| `--config FILE` | Use this configuration for every file, as `golyze run` does |

With paths, which mean what they do for [`golyze run`](#targets), only the issues in them are recorded.

- **Run it yourself**, for issues that come without new code: when you adopt golyze or a rule, or after an upgrade that finds more. Do not put it into a hook or an agent's instructions, since it records what an agent just added as well.
- **Suppressions** are recorded only with `--rules golyze/new-suppression`, where that rule is on, and the `golyze.yaml` files that apply to the packages only with `--rules golyze/weakened-config`, whatever its level, with the `ignore` directives of `go.mod` and what the [rules of the repository](configuration.md#changes-to-your-own-rules) detect that these files have at `warning` or `error`. Without `--rules`, golyze says how many suppressions without an approval it left out. Use both once, for the [first record](configuration.md#set-it-up).
- **Syntax and type errors** are not recorded. golyze prints them, records the rest and exits with 1. Fix them and record again, because they hide other issues of their packages.
- **One run sees one build.** If CI also lints for another OS or with other build tags, run the command there too, or with `GOOS=...` or `GOFLAGS=-tags=...`. Each run adds a file with what is still missing.

It exits with 0 also when there is nothing to record, and with 2 for wrong usage or configuration or when golyze could not analyze some code.

## `golyze baseline move`

When you rename a function with recorded issues, or move it to another package, the baseline no longer matches. `golyze baseline move` gives the numbers of the old entry to the new one, in a new file to commit:

```console
$ golyze run
internal/db/client.go:42:12: error: unchecked error (local/errcheck)
(*Client).Close is gone from internal/db. If it is (*Client).Shutdown now, run: golyze baseline move 'internal/db:(*Client).Close:local/errcheck' 'internal/db:(*Client).Shutdown:local/errcheck'
golyze: fail: 1 error in 12 packages; 2948 in the baseline not shown
$ golyze baseline move 'internal/db:(*Client).Close:local/errcheck' 'internal/db:(*Client).Shutdown:local/errcheck'
moved 1 finding to internal/db:(*Client).Shutdown:local/errcheck in .golyze/approvals/c04be1977a3d.yaml
```

An entry is `<package directory>:<declaration>:<rule>`. Leave the rule out of both to move the entries of every rule of a declaration:

```console
$ golyze baseline move 'internal/db:(*Client).Close' 'internal/db:(*Client).Shutdown'
moved 3 findings to internal/db:(*Client).Shutdown in .golyze/approvals/5d1f0a9b7c24.yaml
```

`golyze run` prints this one command when its suggestions take every entry that the baseline has for the old declaration to the same new one. Otherwise it prints one command for each rule that it can place: for a rule that it did not report, such as one whose issues are fixed or that `--rules` or a target leaves out, golyze cannot tell where the issues went, and a split function can have them in another package. The command without rules moves every rule whenever you type it.

`golyze run` looks for the old declaration in the same package only. For code that moved to another package, write the entries yourself, with the directory from the module root.

- **The total stays the same**, so an agent can run it too.
- **The old declaration must be gone** from every Go file of its package, whatever the build, and the new one must exist. Both entries have the same rule, or neither has one.
- **Approved suppressions** of the entry move with its violations.
- **It works anywhere in the module**, and does not lint.

It exits with 2 when it cannot move the numbers, and says why.

## `golyze baseline compact`

```console
$ golyze baseline compact
folded in 12 approval files; the baseline has 2931 findings, 18 fewer than before
```

It lints the whole module that the current directory is in, lowers each number to what is left in the code, and puts the files of `.golyze/approvals/` into one `snapshot.yaml` for each package, in `.golyze/baseline/`, and one `.golyze/config/summary.yaml`. Rules in another directory have theirs there. Run it in [one scheduled job](configuration.md#keep-the-baseline-small) on the default branch, not in pull requests: two that both compact conflict.

- **It never raises a number**, so an agent can run it where there is no such job. Issues above the baseline stay above it.
- **Approved suppressions** are lowered to the comments that are left, whether `golyze/new-suppression` is on or not. The first line then has their number too: `the baseline has 2931 findings, 18 fewer than before, and 41 suppressions, 2 fewer`.
- **The summary of the configurations** takes over what is approved or stricter in `golyze.yaml`. What is weaker without an approval stays as it was recorded, and golyze names it. A configuration without a summary gets none, so removing `.golyze/` and compacting accepts nothing.
- **What the rules of the repository detect** is recorded in the same way. For a rule in another directory, golyze writes to the `.golyze/` there, and folds in the approvals of rules that it has.
- **What the run cannot see keeps its number:** rules that are off or whose [premise](custom-rules.md#premises) does not hold, packages that do not type-check and those that import them, files that are ignored or generated, and functions in files that the build leaves out, such as `x_linux.go` on macOS. golyze prints how many issues that are.
- **Run it with the build of `golyze run`.** When CI lints for several, an issue that only another build finds in a file they share is lowered away.
- **Only the files that it read are removed**, so a pull request with a new file passes also when it is merged later. For the same reason, golyze puts a `README.md` into `.golyze/approvals/`: without a file that stays, git can take the directory for renamed and report a conflict.
- **After two branches that each moved the same entry**, golyze stops when folding in both would raise the total, and names the entry.
- **Running it again** changes nothing.

`--config FILE` uses this configuration for every file, as `golyze run` does. Nothing is written when golyze exits with 2: for wrong usage or configuration, a baseline that it cannot read or fold in, code that it could not analyze, or a baseline that changed in the meantime.

## `golyze config show`

```console
$ golyze config show internal/db/client_test.go
configuration: golyze.yaml

local/errcheck              off      golyze.yaml:9 (overrides: **/*_test.go)
govet/shadow                error    lint/base.yaml:2 (extends)
    ignore-names: [err]
golyze/invalid-suppression  error    always on
local/no-time-now           warning  golyze.yaml:5
    defined in .golyze/rules/no-time-now.yaml
staticcheck/SA5007          error    golyze:recommended
```

It prints the rules in effect for one Go file or `go.mod`, from the `golyze.yaml` nearest to the file. `--config FILE` shows another configuration, as for `golyze run`. Under each rule are the options that differ from the default, `fix` where the rule's entry sets it, and the [premise](custom-rules.md#premises) of a rule that has one, with what the `go.mod` of the file's module has when it does not hold. An option is followed by its own place when another entry than the level's sets it.

A place is the line of the rule's entry, or the name of the preset. Rules that are off are listed only when a file or an override turned them off, or `golyze:recommended` leaves them out of test files.

For a file that `golyze run` does not lint even when named, it says why instead, such as a glob in `ignores` or a build constraint. A file under a directory that `./...` skips, such as `testdata` or one that `go.mod` ignores, gets a note and its rules.

For a `go.mod`, it lists only the rules that can report there: the [Go rules](custom-rules.md#analyzers) of the repository, `golyze/weakened-config` and `golyze/missing-baseline`. A note says that a run reports on `go.mod` when it lints a package of the module, not when it names only files. A `go.mod` that `ignores` matches gets the reason instead.

`golyze/weakened-config` and `golyze/missing-baseline` are about the module, so overrides and `ignores` do not reach them, and a run that names only files reports them too. Their level is that of the entry under `rules`, and they stay listed for a `go.mod` that `ignores` matches. Where a [record](configuration.md#approving-weaker-configuration) has a higher level, as after a level was lowered without approval, the level is that of the record and the place is its `.golyze`. A level that only a nested `golyze.yaml` of the module raises is not seen.

It exits 0, or 2 for a file that does not exist, a mistake in the configuration, a package that go cannot list, or, for a `go.mod`, a baseline that cannot be read. The findings in the code play no role. With Go rules enabled, it builds and runs them first, as `golyze run` does, so it runs code from the repository.

## `golyze config schema`

It prints on stdout a JSON Schema (draft 7) of `golyze.yaml`, with each built-in rule, its description and its options with their types and defaults, and the preset. It reads no file, so the output depends only on the golyze you run. `local/` IDs are accepted without a check. How to use it: [Editor completion](configuration.md#editor-completion).

The schema and golyze reject the same unknown keys, unknown built-in rules, and unknown options and wrong types of a rule that is on, with these differences:

- It checks the options of a rule that is `off` too, which golyze does not.
- It looks no deeper than the type of an option that is a map or a list, and does not check what a text holds, such as a regular expression.
- It accepts any option of a `local/` rule, and does not look for the rule.
- It rejects some values that golyze takes by chance, such as `true` or a number for an option that is a list of words, or a number for a path in `ignores`.

## `golyze lsp`

```sh
golyze lsp
```

A language server for editors, on stdin and stdout. It shows the findings of `golyze run` next to a language server for Go, such as gopls, with unsaved files as they are in the editor. It also offers their [fixes](#fixes). [Editors](editors.md) has the configuration for Neovim.

**Trust.** golyze checks a module only when it lies in a directory that the editor's settings for the server name in `initializationOptions`:

```json
{ "trusted": ["/home/me/src/my-project"] }
```

The paths are absolute, and a symbolic link counts as the directory that it leads to. Checking a module, and making a fix in it, can run code: the [Go rules](custom-rules.md#analyzers) of the repository, also those of a `golyze.yaml` above the trusted directory, and the C compiler for packages that use cgo. So name the repositories that you trust, and not the directory that you clone everything into. In a module that is not trusted, golyze starts no process, and says once how to trust it when a `golyze.yaml` applies.

**When it checks.** When a file is opened or saved, and when a `.go` file, `go.mod`, `go.work`, `golyze.yaml` or a file below `.golyze` changes on disk, if the editor reports that. It checks the whole module that the file is in, as `golyze run` does in the root of the module. A new check ends the one that runs. A module where no Go file has a `golyze.yaml` in its directory or above is not checked.

**Workspaces.** When a `.go` file or `go.mod` of a module in a `go.work` workspace changes, golyze then checks the modules that have an open file and depend on that module, directly or not: by a requirement in `go.mod` or by an import. They are checked one at a time, after the module of the changed file, each trusted as above. A module that depends on it and has no open file is not checked, and its findings are removed.

**What it shows.** `error` findings as errors and `warning` findings as warnings, with the hint below the message. It underlines from the start of a finding to its [end](#output-formats), and no further than the first line, so that a finding about a loop does not underline its body. Without an end, it underlines the name or number at the start. It leaves out:

- findings that a comment or the [baseline](configuration.md#old-violations) hides, and those at `shadow`;
- `golyze/typecheck` and `golyze/syntax`, which the language server for Go shows.

**While code does not compile.** golyze cannot analyze a package that does not compile, nor those that import it. The editor keeps their last findings, moved with their lines, until golyze can analyze them again, and says how many packages that are. A finding goes away when its line is changed or removed. One that was fixed elsewhere stays until then.

**Fixes.** golyze offers code actions, and changes nothing on its own:

- **Quick fix** (`quickfix`): the fix of one finding, as `golyze run` makes it, with the imports that it needs. A safe one is marked as preferred. The title of any other ends in "(suggestion)", and it may change what the code does. golyze lints the module with the fix once you choose it. If a package would not compile any more, the text stays as it is and the editor shows why.
- **All safe fixes of a file** (`source.fixAll.golyze`): what `golyze run --fix` changes for the findings of the file. golyze first checks the text that the editor has, so an editor can ask for it before each save. [Editors](editors.md) shows how to turn that on.

There is no quick fix after an edit until the next check, also after an edit in another module of the workspace that the check reads. The same goes for the findings that stay while code does not compile. In a file with unsaved changes, golyze does not remove unused rule IDs from `//golyze:ignore` comments, because a few rules look at the path of a file and find nothing in unsaved text. An editor has to support code action literals, and for quick fixes also `codeAction/resolve` for the edit.

**When something is wrong.** If golyze cannot check a module, for example because of a mistake in `golyze.yaml`, the findings stay as they were and the editor shows the reason once. It also shows which rule failed in which package. The log of the language server has the details, and every check with its time.

## `golyze skill`

```console
$ golyze skill list
golyze-rule	Turn a convention of the repository into a golyze rule. Use when asked to write or improve a lint rule, or to find what a linter could check in AGENTS.md or CLAUDE.md.
golyze	Lint Go code with golyze and fix what it reports. Use after editing Go files, and before adding a suppression comment or changing golyze.yaml.
$ golyze skill get golyze
```

A skill tells a coding agent how to work with golyze. It is part of the binary, so it describes the version that is installed. `golyze skill get` prints it as Markdown in the [Agent Skills](https://agentskills.io) format.

- **`golyze`** covers which command to run after an edit, how to read the findings, and what to do when one cannot be fixed. It has the agent ask you before it approves a suppression, records a baseline or weakens a rule.
- **`golyze-rule`** covers [rules of your own](custom-rules.md). The agent looks for conventions in `AGENTS.md` and `CLAUDE.md` that a linter can check, and proposes them. The rules you agree to it writes, tests and adds at `shadow`, and it asks you before one goes to `warning` or `error`.

The skill that `golyze init` installs is `golyze`, whose text names the other one. To start with that, tell the agent to run `golyze skill get golyze-rule` and to follow it.

Both commands work in any directory and without network access. An unknown name exits with code 2 and lists the skills.

## Output formats

`golyze run` prints the same for people and coding agents. `--format` takes:

- **`text`** (the default): a line for each issue, with the location, the level, the message and the rule, and the hint below it when the rule has one. The outcome is the last line.

  ```text
  token/token.go:13:9: error: Do not call time.Now. (local/no-time-now)
  	hint: Use clock.Now so tests can control time.
  golyze: fail: 1 error in 4 packages
  ```

  For golyze's rules about its comments and configuration, the line below is `next:` instead of a hint. The command to run, if there is one, stands at the end, so it can be pasted.
  A message of several lines is on one line, and each line of a hint is indented. Control characters are written as in Go, such as `\x1b`.
- **`json`**: every issue, including those of rules at the `shadow` level, with messages and hints as the rules give them, and the outcome in `Outcome`. A finding at `shadow` that golyze [cannot show](#golyze-rule-sample) is not among them.
  An issue has its start in `Pos` (`Filename`, `Line` and `Column`) and, when its rule gives one, its end in `End` (`Line` and `Column`), which is the first byte after the finding. Lines and columns count from 1, and **columns count bytes**, not characters: in `é := f()`, the column of `f` is 7. `End` is left out when the rule gives none, and when golyze cannot place it: it is in another file because of a `//line` directive, a `//line` directive without a column leaves the column unknown or puts the end before the start, or, in a file that uses cgo, the finding holds code that cgo rewrote, such as a use of `C`. A finding of a [pattern rule](custom-rules.md) has its `End` there too, since it is placed in the file as written.

Issues and the outcome go to stdout, and errors to stderr.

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
- **What follows** says what is not listed or linted: `only ...` for the rules of [`--rules`](#only-some-rules), `59 not shown` after `--max-diagnostics`, the issues that [`--new`](#only-what-a-change-added) or a [baseline](#with-a-baseline) leave out, the packages that were [not analyzed](#targets) because of errors, the [other modules and the directories that go cannot import](#targets), and `not all code could be analyzed` when golyze lints only a part.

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
| `Unimportable` | The directories that go cannot import and that are not linted |
| `NothingToLint` | `Filename` and `Reason` of each named file, when no package is linted |
| `Incomplete` | `true` when not all that was asked for was done, so issues can be missing |

## Exit codes

All commands use the same codes. For `golyze run` (a match of [`golyze rule try`](#golyze-rule-try) is no fault, so it exits with 0):

| Code | Meaning |
|---|---|
| 0 | Done: no issue at the `error` level, apart from those in the [baseline](configuration.md#old-violations) |
| 1 | A fault in what was checked: at least one issue at the `error` level, or code that does not parse or type-check |
| 2 | golyze could not do what it was asked, and the message says why: an unknown flag, rule ID or option, a target that matches nothing, a pattern rule whose [example](custom-rules.md#pattern-rules) does not hold, or code that could not be analyzed, such as with a directory or Go file that go cannot read. That is one without permission, a link that leads nowhere, or a file with a malformed `//go:build` line, also when `ignores` names it |

A run that could analyze only part of the code exits with 2 even when it lists issues.

With `golyze run --deny-warnings`, an issue at the `warning` level also exits with 1, so CI can fail on warnings without a second configuration. The output is the same, and `warning` issues keep their level. Issues at the `shadow` level still do not count, and the other exit codes stay the same.

## Cache

Results are kept in `golyze` under the user cache directory (`~/Library/Caches` on macOS, `~/.cache` on Linux). Set `GOLYZE_CACHE` to move it, for example to a directory your CI saves between runs. A relative path starts at the current directory. Saving the cache helps the most with rules written in Go: the binary that golyze builds with them is kept there too, also with `--no-cache`.

golyze removes old entries by itself:

- **Results, binaries, cgo's output and the copies that `--new` makes** go when no run has used them for five days. `golyze run` looks for them once a day, at its end. It spends about a hundredth of a second on that, or a tenth of the time of a run that took more than 0.3 seconds, so a large cache takes several runs. With `--no-cache` it does not look.
- **Binaries with Go rules**, of about 60 MB each, also go when a new one is stored and there are more than ten. The ten used last stay, and those that a run is using.

A run without changes only uses the result of the last run. After five days of such runs, the next edit can therefore take as long as a first run.

Runs can share the cache at the same time: what one removed, another computes or builds again. golyze removes only its own files, so other files in the directory that `GOLYZE_CACHE` names stay.

`--new` keeps a copy of the repository there, in `changed`, for each working tree it has run in, and a second one where an ignored file may have broken the old code. A copy has the files as they were before the change, and the ignored files that the build reads or read before the change, such as generated code. Files that a git filter such as git-crypt decrypts are decrypted in the copy too. Leave `changed` out of a cache that others can read.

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
- **What is counted:** issues at `error` and `warning`. Syntax and type errors are left out, and so are the rules about golyze's own comments and configuration, such as `golyze/new-suppression`.
- **A finding stays open** while its package does not type-check, and while it is there, also when `--new` no longer shows it after a merge. So it does in a run that did not look for it: with another `--config`, for another build, on another branch, or when a rule failed. On a new branch, golyze first has to find it there again. And so it does when its function is gone and an old finding on the same line of another function can be it under a new name. [`--rules`](#only-some-rules) and targets only narrow what is shown, so a run with them still notes that a finding is gone. One that no run has found for 30 days is dropped without an outcome.

**Where:** `golyze` in `$XDG_STATE_HOME`, or `~/.local/state/golyze`, and `~/Library/Application Support/golyze` on macOS. `GOLYZE_STATE` names another directory, and a relative path starts at the current directory. It has a directory for each module path, which all checkouts of the module on the machine share:

- `outcomes.json` has the totals above, for each rule.
- `open-<checkout>.json` has the findings of one checkout that are still open: the package, declaration, rule, file and line, the commit and branch, short hashes of the line, of up to five lines on each side and of the rule's settings, how many runs showed it, and the day of the last run that found it. It holds no source code. The hash of a line has 16 bits. Many texts share one, but someone who can read the file can still check a short list of guesses at a password in the line.

When golyze cannot write there, the run goes on as if it could, and `-v` says why. To delete the numbers, remove the directory of the module or the whole `golyze` directory. The next run starts from nothing. To keep none, set `GOLYZE_STATE` to a path that is not a directory, such as `/dev/null`.

See [Command line in the design doc](design.md#command-line) for the reasoning behind the names and flags.
