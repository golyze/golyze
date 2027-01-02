# Command line

This page lists the commands of golyze, and says what they have in common: output formats, exit codes and the cache. Each command with flags has a page of its own.

```sh
golyze <command> [flags] [arguments]
```

Flags can come before, between or after the arguments of a command. After `--`, everything is an argument, and `-` on its own is one too, as is `-:6`. An unknown flag, or an argument a command does not take, is a usage error.

`golyze --help` lists the commands, and `golyze <command> --help` prints the flags of one. `golyze help <command>` does the same. [Command line in the design doc](design.md#command-line) has the reasoning behind the names and flags.

| Command | What it does |
|---|---|
| [`golyze run [paths]`](cli-run.md) | Lint. Without paths, the whole module that you are in |
| `golyze rule list` | List every built-in rule with a one-line description. `(recommended)` and `(modern)` mark those in `golyze:recommended` and `golyze:modern` |
| `golyze rule new <name>` | Write a [rule in Go](custom-rules.md#write-one) to start from, with a test |
| [`golyze rule add <package>[@version] ...`](cli-rule-add.md) | Add published analyzers to the rules of the repository |
| [`golyze rule rename <old> <new>`](cli-rule-rename.md) | Give a rule of the repository another ID, everywhere the repository names it |
| [`golyze rule sample <rule>`](cli-rule-sample.md) | Print the findings of a rule to read, to judge whether it is right |
| [`golyze rule held <rule>`](cli-rule-held.md) | List the findings of a rule that `golyze run` holds back, and why |
| [`golyze rule stats [<rule>]`](cli-rule-stats.md) | Print what is known about the usefulness of each rule, and name those that are often not useful |
| [`golyze rule demote`](cli-rule-demote.md) | Lower style rules that are often judged not useful from `error` to `warning` |
| [`golyze feedback <rule> <file>:<line>`](cli-feedback.md) | Record whether a finding was useful |
| [`golyze baseline [paths]`](cli-baseline.md) | List the recorded findings that are left |
| [`golyze baseline update [paths]`](cli-baseline-update.md) | Make the [record of existing findings](configuration.md#old-findings) match the code |
| `golyze version` | Print the version |
| [`golyze explain <rule or linter>`](cli-explain.md) | What a rule checks, its options and its level |
| [`golyze config show <file>`](cli-config-show.md) | The configuration in effect for a file, and where each value comes from |
| [`golyze config schema`](cli-config-schema.md) | Print a JSON Schema of `.golyze.yaml` for editors |
| [`golyze init`](cli-init.md) | Write a first `.golyze.yaml` for a module, a workspace or the modules below |
| [`golyze lsp`](cli-lsp.md) | Show the findings in an editor, as a language server on stdin and stdout |
| [`golyze skill list`](cli-skill.md) | List the instructions for agents |
| [`golyze skill get <name>`](cli-skill.md) | Print instructions for agents that match the installed version |

## Output formats

`golyze run` prints the same for people and coding agents. `--format` takes:

- **`text`** (the default): a line for each finding, also for several on one line of code, with the location, the level, the message and the rule. The outcome is the last line.

  ```text
  token/token.go:13:9: error: do not call time.Now; use clock.Now so tests can control time (local/no_time_now)
  golyze: fail: 1 error in 4 packages
  ```

  A message of several lines is on one line. What belongs to a finding follows on indented lines: another place that a built-in rule refers to, as in `line 6: other import of "strings"`, or why `golyze baseline update` did not record it. It is part of the finding, so it is not counted, and a comment that suppresses the finding removes it too. The command to run, if there is one, stands at the end, so it can be pasted.
- **`json`**: every finding, including those of rules at the `shadow` level, with messages as the rules give them, what belongs to a finding in its `Note`, and the outcome in `Outcome`. A finding at `shadow` that golyze [cannot show](cli-rule-sample.md) is not among them.

Findings and the outcome go to stdout, and errors to stderr.

### Positions in JSON

A finding has its start in `Pos` (`Filename`, `Line` and `Column`) and, when its rule gives one, its end in `End` (`Line` and `Column`), which is the first byte after the finding. Lines and columns count from 1, and **columns count bytes**, not characters: in `é := f()`, the column of `f` is 7.

`End` is left out when the rule gives none, and when golyze cannot place it:

- it is in another file because of a `//line` directive;
- a `//line` directive without a column leaves the column unknown or puts the end before the start;
- in a file that uses cgo, the finding holds code that cgo rewrote, such as a use of `C`.

### Names in the text

In the `text` format and in the other text of the commands, names and other text from the repository are printed without quotes, so a file name has one spelling and can be copied.

- **Escapes:** only control characters, invisible format characters such as the bidirectional marks, line and paragraph separators, and bytes that are not UTF-8 are written as in Go, such as `\x1b`, `\u202e` and `\xff`. The other characters stay as they are, wide spaces included.
- **Quotes:** a glob that a message quotes, such as `ignores "…"`, and a quoted entry of `extends` or of the baseline keep their quotes and are escaped inside them in the same way.
- **A `weaker:` line** quotes only a glob, or the directory after `from`, that is empty or has a space, a quote or an escaped character, and writes `\` as `\\` and `"` as `\"` inside the quotes.
- **Other formats:** `json`, the patch of [`--diff`](fixes.md) and commands that are there to paste into a shell quote names by their own rules.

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
- **The counts** are of the findings at `error` and `warning` and of the linted package directories.
- **What follows** says what is not listed or linted: `only ...` for the rules of [`--rules`](cli-run.md#only-some-rules), `59 not shown` after `--max-diagnostics`, the findings that [`--new`](new-findings.md) or a [baseline](cli-run.md#with-a-baseline) leave out, the packages that were [not analyzed](cli-run.md#code-that-does-not-compile) because of errors, the [other modules and the directories that go cannot import](cli-run.md#what-a-run-leaves-out), and `not all code could be analyzed` when golyze lints only a part.

A wrong flag, such as one that golyze does not have, prints the usage and no outcome.

`Outcome` in the JSON report has the same:

| Field | Meaning |
|---|---|
| `Result` | `pass`, `fail` or `error` |
| `Rules` | The rules of [`--rules`](cli-run.md#only-some-rules) |
| `Shadow` | Those of `Rules` at the `shadow` level |
| `Errors`, `Warnings` | The number of findings at each level, also those that are not listed |
| `Packages` | The number of linted package directories |
| `NotShown` | The findings that `--max-diagnostics` left out |
| `NotAnalyzed` | `Dir` of each package that errors in the code kept the rules from running on. `TestsOnly` is `true` when that is so only for its tests |
| `OtherModules` | The directories of the modules that are not linted |
| `ChangedModules` | With `--new`, those of `OtherModules` that the change has a file in |
| `Unimportable` | The directories that go cannot import and that are not linted |
| `NothingToLint` | `Filename` and `Reason` of each named file, when no package is linted |
| `Incomplete` | `true` when not all that was asked for was done, so findings can be missing |

## Exit codes

All commands use the same codes. For `golyze run`:

| Code | Meaning |
|---|---|
| 0 | Done: no finding at the `error` level, apart from those in the [baseline](configuration.md#old-findings) |
| 1 | A fault in what was checked: at least one finding at the `error` level, or code that does not parse or type-check |
| 2 | golyze could not do what it was asked, and the message says why: an unknown flag, rule ID or option, a target that matches nothing, a `GOOS` and `GOARCH` that Go does not have together, a [rule of the repository](custom-rules.md) that does not build, or code that could not be analyzed, such as with a directory or Go file that go cannot read. That is one without permission, a link that leads nowhere, or a file with a malformed `//go:build` line, also when `ignores` names it. It also means [code that needs a newer Go](#code-that-needs-a-newer-go) than golyze was built with |

A run that could analyze only part of the code exits with 2 even when it lists findings.

With `golyze run --deny-warnings`, a finding at the `warning` level also exits with 1, so CI can fail on warnings without a second configuration. The output is the same, and `warning` findings keep their level. Findings at the `shadow` level still do not count, and the other exit codes stay the same.

### Code that needs a newer Go

golyze parses and type-checks code with the Go that it was built with, which cannot read all of a later release. `golyze run` then exits with 2, reports no findings, and names what it cannot do, when:

- the `go` line of a module of the run, or the build constraint of one of its files that the installed Go builds, asks for a later release than golyze was built with. A file that the installed Go leaves out, such as one with `//go:build go1.28` under Go 1.27, is not checked and does not fail the run, like one for another `GOOS`;
- the installed Go is of a later release, and a package of its standard library that the run needs does not parse or type-check. Much of a newer standard library can still be read, so a module with the `toolchain` line of a newer release is linted as long as nothing it imports is out of reach.

Install a golyze built with that Go, or build golyze with it. When the go command cannot get the Go of the `go` line, as with `GOTOOLCHAIN=local`, the message also has the error of the go command, and you need that Go too. For the standard library, you can also run golyze with the Go it has, such as with `GOTOOLCHAIN=go1.27.5`. With [Go rules](custom-rules.md#analyzers), golyze builds them outside your module, where its `go` and `toolchain` lines do not count. So the message says to set the `go` line in the `go.mod` of the rules, which has golyze build them again with that Go.

## Cache

Results are kept in `golyze` under the user cache directory (`~/Library/Caches` on macOS, `~/.cache` on Linux). Set `GOLYZE_CACHE` to move it, for example to a directory your CI saves between runs. A relative path starts at the current directory. It can be inside the module: the go command and golyze take nothing in it for a package. Saving the cache helps the most with rules written in Go: the binary that golyze builds with them is kept there too, also with `--no-cache`.

Checkouts of a repository on the same machine, such as one `git worktree` for each task, share the results of packages that are the same in both. So the first run in a new one takes little longer than a run after an edit. With [rules in Go](custom-rules.md#analyzers), and for packages that use cgo, each checkout has results of its own.

golyze goes by size and modification time to tell whether a file or a directory changed. When CI sets the times to a constant and restores the cache, a run can miss an edit that keeps the size of a file and, when the times of directories are set too, a new file. Run `golyze run --no-cache` there, or leave the times as the checkout sets them: golyze then reads the files again, and still takes the results of unchanged code from the cache.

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

A directory in the cache can be a symbolic link, for example `changed` to another disk. golyze then uses what it leads to, and removes no old entries there.

> [!WARNING]
> Let only those write to the cache whom you would let run code as you. With [Go rules](custom-rules.md#analyzers), golyze runs the binary that it finds in the cache without checking it, also with `--no-cache`. It also writes through symbolic links in the cache, wherever they lead. This matters for:
>
> - **A cache that CI saves:** a job that runs the code of others, such as for a pull request from a fork, must not save a cache that other jobs restore. GitHub describes [which workflows can write to a cache](https://docs.github.com/en/actions/reference/workflows-and-actions/dependency-caching#cache-access-for-low-trust-workflow-triggers).
> - **A cache inside a repository:** a commit can bring a binary or a link into it.

`--new` keeps a copy of the repository there, in `changed`, for each working tree it has run in, and a second one where an ignored file may have broken the old code. A copy has the files as they were before the change, and the ignored files that the build reads or read before the change, such as generated code.

> [!WARNING]
> Leave `changed` out of a cache that others can read. Files that a git filter such as git-crypt decrypts are decrypted in the copy too.
