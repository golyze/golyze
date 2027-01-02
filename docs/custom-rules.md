# Custom rules

Rules of your own live in `.golyze/rules/`, next to `.golyze.yaml`. Their IDs start with `local/`, and a rule runs only when `.golyze.yaml` lists it. [`golyze run --new`](new-findings.md) lists a change that lowers its level or removes it, as for a built-in rule. It also lists a change to what the rule detects while it is at `warning` or `error`, but not one that comes with a new version of a module that the rules require: review that as you do for other dependencies.

A rule is an analyzer in Go, one that you [write](#write-one) or a [published one](#use-a-published-one). golyze [builds them](#how-they-run) by itself and keeps the result.

golyze reads no YAML files in `.golyze/rules/`. One that is there, such as a rule for a version of golyze that had them, is an error with exit code 2.

A coding agent can find conventions in `AGENTS.md` that a rule could check, and write the rules you agree to: tell it to run [`golyze skill get golyze-rule`](cli-skill.md) and to follow it.

## Analyzers

An analyzer for golyze is a plain [`go/analysis`](https://pkg.go.dev/golang.org/x/tools/go/analysis) analyzer. It needs no golyze package, so the same code also works in other drivers, such as `go vet -vettool`.

### Write one

`golyze rule new` writes an analyzer to start from, with a test:

```console
$ golyze rule new no_time_now
wrote .golyze/rules/notimenow.go, with a test in .golyze/rules/notimenow_test.go and its examples in .golyze/rules/testdata/src/notimenowtest/notimenowtest.go
next: edit the rule and the examples, run `go test ./...` in .golyze/rules, then add local/no_time_now: shadow under rules in .golyze.yaml
```

- The rule reports calls of `time.Now` and passes its test as it is, so a later failure comes from your edit.
- The files go to `.golyze/rules/` next to the `.golyze.yaml` in effect, or in the current directory without one. golyze prints what to add to `.golyze.yaml` and does not change it. At the root of a module without one, it names [`golyze init`](cli-init.md) first, which turns on the rules of `golyze:recommended` for the module and is therefore the user's decision.
- A name has lower-case letters, digits and `_`. One that is taken is an error, and nothing is written.
- At `shadow`, the rule's findings fail no run, and `golyze run --new` does not list a change to it while you refine it. While another Go rule is at `warning` or `error`, it prints a [`weaker:` line](run-messages.md#weaker) for the changed code all the same, since it cannot tell which rule uses which code.

`.golyze/rules/` is a Go module of its own, which keeps the rules' dependencies out of your project. `golyze rule new` and [`golyze rule add`](#use-a-published-one) create it when there is none. Its path ends in `/rules`, such as `example.com/shop/rules`, or in `/golyzerules` when your module already has a package at that path. In a repository with a `go.work` file, set `GOWORK=off` for the `go` commands that you run there.

The package of the module lists the analyzers in a variable named `Analyzers`:

```go
// .golyze/rules/rules.go
package rules

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/types/typeutil"
)

var Analyzers = []*analysis.Analyzer{Clock}

var Clock = &analysis.Analyzer{
	Name: "clock",
	Doc:  "use Clock instead of time.Now",
	Run: func(pass *analysis.Pass) (any, error) {
		for _, file := range pass.Files {
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if fn := typeutil.StaticCallee(pass.TypesInfo, call); fn != nil && fn.FullName() == "time.Now" {
					pass.Reportf(call.Pos(), "use Clock instead of time.Now")
				}
				return true
			})
		}
		return nil, nil
	},
}
```

golyze refuses a module with exit code 2 when [`analysis.Validate`](https://pkg.go.dev/golang.org/x/tools/go/analysis#Validate) does, as `go vet -vettool` would, and names what is wrong. So each analyzer needs a `Doc`, a `Run` and a `Name` that is a Go identifier: `no_exit` works, `no-exit` does not.

After you import another package, run `go mod tidy` there. Enable the rule in `.golyze.yaml`. The ID is `local/` and the analyzer's `Name`:

```yaml
extends:
  - golyze:recommended

rules:
  local/clock: error
```

```console
$ golyze run
token/token.go:13:9: error: use Clock instead of time.Now (local/clock)
golyze: fail: 1 error in 4 packages
```

- **Positions:** report every finding at a position in a `.go` file, an assembly file (`.s`) or `go.mod`; for one about a whole package, use the `package` clause of a file that is not generated, since golyze drops findings in generated Go files (not in generated assembly). golyze cannot show a finding without a position or in another file, so at `warning` or `error` the run fails with exit code 2 and names the rule; at `shadow` it leaves the finding out without a message, and [`golyze rule sample`](cli-rule-sample.md) and `golyze rule stats` name it. A position in a `.go` file of the standard library or of another module is shown, but [`golyze baseline update`](cli-baseline-update.md) cannot record it.
- **The module:** `pass.Module.GoMod` is the path of the module's `go.mod`, and `pass.Module.GoVersion` has the `go` prefix that `go/version` takes, such as `go1.25`, as under `go test`. From Go 1.27, `go vet -vettool` leaves the prefix out. An analyzer that adds `go` itself reads an invalid version under golyze, as it does under `go test`.
- **Declarations in other packages:** do not decide by the line on which another package declares something. A change that only moves the declaration to another line does not make golyze check the importer again, so its cached findings stay; `golyze run --no-cache` shows the current ones. A line number in a message does follow the declaration, when the source of the checked package names what is declared. It does not if `golyze run -v` says that the `Go rules may look up what the source does not refer to`: then a move to another column or file can leave old findings too.
- **Tests:** use [`analysistest`](https://pkg.go.dev/golang.org/x/tools/go/analysis/analysistest), as for any analyzer. In a repository with a `go.work` file, run them with `GOWORK=off go test ./...`.
- **Other fields of a diagnostic:** golyze prints neither `URL` nor `Category`, nor a suggested fix without edits. Each entry of `Related` becomes a finding of its own at its position, which a comment that suppresses the main one does not cover. The text of an entry that golyze cannot show there, such as one in another package, follows the message of the main finding.
- **Options:** `options` in `.golyze.yaml` set the analyzer's flags. Each takes a string, a number or a boolean. For several values, write one string in the form that the flag reads, such as `names: "Run,Stop"`. Some flags read one value each time they are set, and `options` set a flag once: [set those in Go](golangci-lint.md#settings-with-several-entries). A list, a map or `null` is an error. An unknown option is one too, and so are [different options in some files](configuration.md#options-per-file). `golyze explain local/<name>` lists the options with the usage text of their flags.
- **Paths in options:** golyze can start in any directory of the module, so write the path of a file next to `.golyze.yaml` as `file: "${configDir}/banned.txt"`. `${configDir}` stands for the directory of the file that the option is written in, also when another one extends that. golyze does not notice when the content of such a file changes: a run with `--no-cache` reads it again.
- **Facts:** golyze encodes an analyzer's facts with `encoding/gob`, as `go vet` does. A package that imports another reads only what the encoding keeps of its facts: an unexported field is empty there, unless the type has a `GobEncode` method that writes it. A fact that cannot be encoded fails the run, with the analyzer's name.
- **No state between packages:** do not collect anything in package variables. golyze skips packages whose results are in the cache, and does not clear the variables between two packages as `go vet` does, which starts a process for each. Pass what another package needs as a fact. A rule that writes to a package variable while it checks a package also [takes longer](#rules-that-keep-state).

### Write the message

Say in the message what is wrong and what to do instead. It is all that golyze and other drivers print of a finding:

```go
pass.Reportf(call.Pos(), "do not call time.Now; use clock.Now so tests can control time")
```

The reason and the exceptions go to the analyzer's `Doc`, which [`golyze explain local/<name>`](cli-explain.md) prints. Leave nothing there that the fix needs, since a coding agent rarely runs that command by itself.

### Offer a fix

The fix is the first one in the diagnostic's `SuggestedFixes` that has edits. It is a suggestion: [`golyze run --fix-suggestions`](fixes.md) applies it, and `--fix` does not. When it never changes what the code does, say so in `.golyze.yaml`:

```yaml
rules:
  local/oldlog: { level: error, fix: safe }
```

A fix can edit the files of the package that the finding is in. golyze adds imports of the standard library that a fix needs, and removes those that it leaves unused. When the code no longer type-checks with a rule's fixes, golyze leaves them out in that package and names the rule on stderr.

### Use a published one

`golyze rule add` adds the analyzer of a package to the same module. A version can follow the path, as in `go get`:

```console
$ golyze rule add github.com/kisielk/errcheck/errcheck
added errcheck.Analyzer v1.30.0 to .golyze/rules/rules.go
next: add local/errcheck: shadow under rules in .golyze.yaml
```

It takes several packages at once, and then prints the lines for `.golyze.yaml` as one block.

- It downloads the package and reads its source, and does not run it. `golyze run` does, once the rule is on.
- The package has to offer exactly one analyzer: a variable, as most have, or a function that needs no arguments. For any other, golyze does not add it, prints what the package offers and says what to write.
- Many projects have their analyzer in a package below the one that they are known by. golyze then names the packages of the module that have one, those below the path that you gave first.
- A package whose name is taken or says nothing, such as `analyzer`, is imported under the name of its module, such as `cyclop` for `github.com/bkielbasa/cyclop/pkg/analyzer`.
- The author chose the analyzer's `Name`, so the ID can differ from the last part of the path.

All analyzers are in one module, so adding a package can change the versions of the others, as `go get` does. golyze prints a line, such as `downgraded github.com/kisielk/errcheck v1.30.0 => v1.8.0`, for each changed module that `go.mod` already required directly, which includes those of your other analyzers. It prints none for a module that was marked `// indirect`.

`go.mod` pins the version, so Dependabot and Renovate can update it. An analyzer that needs settings from code goes into the list by hand, next to your own:

```go
// .golyze/rules/rules.go
package rules

import (
	"example.com/shop/rules/ctxfirst" // your own
	"github.com/kkHAIKE/contextcheck" // published
	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{
	ctxfirst.Analyzer,
	contextcheck.NewAnalyzer(contextcheck.Configuration{}),
}
```

An analyzer can have settings in the flags of another one that it requires, which `options` do not reach. Set those in an `init` function of the rules. For [NilAway](https://github.com/uber-go/nilaway), this leaves the colors out of the messages and names the packages to check:

```go
package rules

import (
	"go.uber.org/nilaway"
	"go.uber.org/nilaway/config"
	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{nilaway.Analyzer}

func init() {
	for name, value := range map[string]string{"pretty-print": "false", "include-pkgs": "example.com/shop"} {
		if err := config.Analyzer.Flags.Set(name, value); err != nil {
			panic(err)
		}
	}
}
```

### How they run

golyze builds itself once more with your analyzers in it, and again when a rule, a dependency or golyze changes, or one of the settings that the `go` command builds with, such as `GOEXPERIMENT` or `CGO_ENABLED`, in the environment or with `go env -w`. What you save while it builds takes effect with the next run. golyze keeps [the last ten binaries](cli.md#cache). The analyzers then share golyze's type checking and cache with the built-in rules. If the build fails, golyze prints the compiler's output and exits with code 2.

The build needs Go 1.27 or later, or what the `go.mod` of the rules asks for, also when your module has an older `go` line. The `go` command downloads it by itself unless `GOTOOLCHAIN` is `local` or names one version. `actions/setup-go` sets `local`, and so do the `golang` images of Docker: there, set `GOTOOLCHAIN=auto` for the command that runs golyze, as the [workflow for CI](getting-started.md#run-it-in-ci) does.

When the `.golyze.yaml` files of a run see different rule modules, golyze builds itself once for each set of modules and runs these builds together. A rule that does not build stops only the runs that lint a file it applies to.

**The rules can change built-in rules.** golyze and your analyzers share one version of each module, the newest that either requires. So a dependency of the rules, or an update of one, can raise a module that golyze links, such as that of a built-in linter, and change what built-in rules report. To check, compare the versions that golyze has with those of the rules:

```sh
go version -m "$(command -v golyze)"
cd .golyze/rules && go list -m all
```

A module that has a newer version in the second list is raised.

**One module is golyze's own copy.** golyze links `honnef.co/go/tools`, the module of staticcheck, from a [copy that it changed](../internal/third_party/honnef/GOLYZE.md), so your analyzers get that copy in the version that golyze has, whatever version their `go.mod` requires. Its packages export what those of upstream do. It differs in this:

- It has only the packages that golyze uses. A rule that imports another one, such as `analysis/dfa/sparse`, `go/gcsizes` or `lintcmd`, does not build, and golyze says that the module is its own copy. `golyze rule add` does not add a package that needs one.
- The result of the analyzer `purity` in `analysis/facts` lists no functions of other modules, except for the standard library, unless your analyzer exports facts of its own. golyze finds out [about single functions](design.md#facts-and-dependency-packages) there, when a rule asks.

What a rule prints to standard output, such as with a `fmt.Println` left in, goes to standard error, so that the output of golyze stays what a script or an agent expects.

When a rule panics, golyze prints the stack once, with the number of other packages it panicked in, and exits with code 2. A rule that returns an error ends the run the same way, and so does one that calls `runtime.Goexit`, as `FailNow` of a `testing.T` does. To go on without the rule, set it to `off` in `.golyze.yaml`.

A rule runs in the process of golyze, so `os.Exit` in a rule ends the run without a report, and with the code 0 as if it had passed. golyze therefore does not build rules that call `os.Exit` or `syscall.Exit` with 0 or with a code that is no constant, and names the place. It does not look for such calls in the modules that your rules import. With another constant, or with `log.Fatal`, the run fails with that code and shows only what the rule printed: return an error instead, which golyze reports with the rule and the package.

A rule with facts also runs on the packages that yours import, those of other modules and the standard library included, and one that fails there ends the run too: without its facts, findings in your packages would be missing. The exception are packages of the standard library that use cgo, such as `plugin`. golyze does not run cgo on them, so expressions with `C` have no type there, and golyze ignores a failure.

When a rule has not returned from a package after 10 seconds, `golyze run` says so on standard error and keeps waiting. It sets no time limit:

```text
golyze: local/clock has been running on example.com/shop/token for 10s
```

`golyze run --new` also runs the rules on the code before the change. A rule that is slow only there is named with the revision, as in `golyze: at origin/main: local/clock has been running …`.

The findings of a rule in a package may depend only on the package, what its imports declare, its facts and its options. golyze does not follow what else a rule reads: cached findings can stay after a change of an environment variable or of another file, such as a list of banned names. The `go.mod` of the package's module is the exception: a rule that reads it sees its edits. `golyze run --no-cache` shows the current findings, as it reads no results from the cache. For a list that golyze should follow, write it in `options`.

A rule that looks past what the package refers to, for example by listing what an import declares, makes golyze check more packages again after an edit. When golyze cannot tell what a rule looks up, `golyze run -v` names the line that causes it.

The first build needs golyze's own source. A release downloads the source of its version with the `go` command, which follows your `GOPROXY` and checks it against the checksum database, and the modules it depends on, 72 MB in all. Compiling all of golyze takes from half a minute to two minutes on a GitHub runner, so a release [starts from packages that are compiled already](#build-from-compiled-packages) where that is faster. Later runs use the binary in golyze's cache, as long as your Go is in the same directory and has the same settings, and need no network, and a build after an edit of a rule takes its modules from the Go module cache. If the download fails, golyze prints what the `go` command said and exits with code 2. A golyze that you built from a clone uses the source there, so keep the clone where it was.

Another checkout of the repository on the same machine, such as one `git worktree` for each task, takes the binary that golyze built for the first one, so its first run skips the build and needs no more disk space. `golyze run -v` says so with `taken from …, which has the same rules`. A checkout gets a build of its own when:

- its rules differ, in a file that is compiled or embedded, or a package that they import from the repository through `replace` does;
- it uses another Go, or other settings of the `go` command, such as `GOEXPERIMENT`;
- the rules, or a module that they use, ask where their source is, for example with `runtime.Caller` to read a file next to it, have a `go:linkname` directive, or use cgo or assembly. The binary knows only the directory that it was compiled in, so a rule would read the files of the other checkout. `golyze run -v` names the line after `not for other directories with the same rules`. `//go:embed` does without it;
- the first build is still running, or a file or directory that it depends on was changed meanwhile, also when the change was undone.

Cached findings are not shared as they are [without a rule in Go](cli.md#cache), since a rule may read other files of its checkout.

> [!WARNING]
> With analyzers enabled, `golyze run`, `golyze baseline`, `golyze baseline update` and `golyze config show` build and run Go code from the repository without asking, as `go test` does. `golyze explain` of a Go rule, or of the linter `local`, does so even when no analyzer is enabled, and so do `golyze run --rules`, `golyze baseline --rules`, `golyze rule sample`, `golyze rule held`, `golyze rule stats` and `golyze feedback` with a `local/` ID of an analyzer that is not enabled for the linted files. `golyze rule rename` does so with all analyzers that a baseline of the repository has, and with those next to the rule or that any configuration in the repository uses, where it has to tell them apart from the rule. `golyze rule sample`, `golyze rule held`, `golyze rule stats`, `golyze rule demote` and `golyze feedback` lint the module, so they build and run analyzers as `golyze run` does. `golyze rule new` and `golyze rule add` run none of it.

#### Build from compiled packages

*(experimental)* On a CI runner without caches, most of the time of a build goes to compiling golyze, its dependencies and the standard library. A release has them compiled already. golyze can download them from GitHub, about 100 MB, and `go build` then compiles the rules alone. With 100 small analyzers and empty caches, a first run took 7 seconds instead of 33 on 4 CPUs. The environment variable `GOLYZE_RULE_BUILD` chooses:

| Value | Build |
|---|---|
| `auto` (default) | From the compiled packages when that spares the `go` command a lot, and in full otherwise |
| `prebuilt` | From the compiled packages. When that does not work, golyze compiles everything and says why on stderr |
| `full` | Compiles everything that is not in the build cache of the `go` command |

`auto` compiles in full, without a word, when:

- the build cache of the `go` command has most packages from an earlier full build;
- `GOTOOLCHAIN` is `local` or names one version, and your Go is another one than golyze was built with. `actions/setup-go` sets `local` from its version 6 on;
- the download fails or would take longer than 30 seconds. golyze then does not try again for an hour.

`golyze run -v` says how the golyze that lints was built, and why. The findings are the same, but `auto` can build a rule with another patch release of Go than yours. Where that matters, set the variable to `prebuilt` or `full`, for all commands that you run, `golyze lsp` included.

- **From compiled packages, the rules run on golyze's Go.** Compiled packages fit only the Go release that compiled them, so the rules are built with the Go that the golyze release was built with, whatever version you have. The release notes and `go version "$(command -v golyze)"` name it. The `go` command downloads it once, about 70 MB, when you have another one. A rule sees that version in `runtime.Version()`, and a finding can change with a fix in the standard library, such as in `go/types`. So a new golyze can bring a new Go to your rules, and with the same golyze they run on the same Go everywhere. `runtime.GOROOT()` stays the directory of your Go.
- **golyze compiles everything all the same** when the compiled packages do not fit or cannot be had: when your Go is of a later minor version than golyze's, when `go.mod` of the rules asks for a later Go, when `GOAMD64`, `GOARM64`, `GOEXPERIMENT` or `GOFIPS140` is not at its default, when a download fails, or when golyze is not from the archive of a release, such as with `go install`.
- **More is compiled than the rules** when they use cgo, or when their `go.mod` requires a later version of a module that golyze has, such as `golang.org/x/tools`, or replaces one. `golyze rule new` writes the version that golyze has.
- **Without access to GitHub**, put the file `golyze_<os>_<arch>.gocache` of the release on a server of yours, and set `GOLYZE_PREBUILT_URL` to the address that `/v1.2.3/golyze_linux_amd64.gocache` follows. `file:///some/directory` works too. golyze uses a file only if it has the checksum in its own binary.

To see for your own rules that both builds report the same, compare them:

```sh
GOLYZE_RULE_BUILD=full golyze run --no-cache ./... > full.txt
GOLYZE_RULE_BUILD=prebuilt golyze run --no-cache ./... > prebuilt.txt
diff full.txt prebuilt.txt
```

When the second command says that it compiled all of golyze, the two builds were the same one, and the comparison shows nothing.

### Rules that keep state

golyze runs a rule on several packages at once. Some published analyzers write to a package variable, or to something else that all their runs share, because `go vet` starts a process for each package. golyze finds them in the source when it builds the rules, and runs each of them on one package at a time. The other rules go on beside them. `golyze run -v` names the rule and the line:

```text
local/decorder runs on one package at a time: …/decorder@v0.4.2/analyzer.go:86: writes to the package variable decNumConf, and in 2 more places
```

This costs time only when the rule itself is slow: `golyze run --timing` shows how long it takes. To avoid it in a rule of your own, keep the variable in the `Run` function. A variable that `sync.Once` sets, or that is only used while holding the same `sync.Mutex`, does not count.

golyze does not find writes through `reflect`, `unsafe` or C. If a run ends with `fatal error: concurrent map writes`, the first lines of the stack name the analyzer.

## Premises

A rule can become wrong when something it relies on changes: a rule against closures that capture loop variables reports only false positives once a module's `go` line reaches 1.22. A rule declares what it depends on under `premise`, and golyze proposes removing it where that no longer holds.

It does so in `.golyze.yaml`, next to the level:

```yaml
rules:
  local/pooled:
    level: error
    premise:
      require:
        golang.org/x/sync: ">=v0.5.0 <v1.0.0"
        github.com/pkg/errors: # any version
  local/loop_capture: { level: error, premise: { go: "<1.22" } }
```

- **`go`** is compared with the `go` line of the module's `go.mod`, as precisely as it is written: `<=1.21` holds for `go 1.21.5`. A `go.mod` without the line counts as 1.16, as the go command reads it.
- **`require`** maps a module that `go.mod` has to require to a range of versions, or to nothing for any version. A version starts with `v` as in `go.mod`, versions are in semantic version order, and a line marked `// indirect` counts.
- A range is one or more of `<`, `<=`, `>`, `>=` and `=`, each with a version, separated by spaces. Everything under `premise` has to hold.

The version is the one on the `require` line of the `go.mod` of the module that the linted file is in. A `replace` to another version, and a workspace that selects a newer one, are not seen.

While the premise holds, the rule works as usual. In a module where it does not, the rule reports nothing, and `golyze run` says so on standard error, one line for each rule and module, or for each failing part where configurations of the module give the rule different premises:

```text
local/loop_capture is no longer needed: it applies to go <1.22, and go.mod has 1.24. Remove it from .golyze.yaml:8
```

The line names every entry to remove: the one under `rules` and the overrides that turn the rule on. It says only that the rule is not needed in this module when removing them may not be safe: the rule is set in a file that the configuration extends or one above the module, the entry replaces one of an extended file, or another module keeps the premise, one of the run or one nested below the `.golyze.yaml`. A module that is neither, such as one beside it whose configuration extends this file by path, is not looked at, and neither is one under `vendor`, `testdata` or a directory whose name starts with `.` or `_`:

```text
local/pooled is not needed in this module: it applies to golang.org/x/sync >=v0.5.0 <v1.0.0, and api/go.mod does not require it (set in .golyze.yaml:3)
```

The line does not change the exit code. The `json` format has the same in `NotNeeded`, and [`golyze config show`](cli-config-show.md) and [`golyze explain`](cli-explain.md) print the premise of a rule.

A premise is for the repository's own rules. It is an error on a built-in rule and under `overrides`, which do not change it. Like [options](configuration.md#order), it is part of the value: a later entry for the rule, in a file that extends this one, replaces it.

## Judging what a rule finds

A rule that fires often is not thereby right. Before you raise one from `shadow`, read some of what it finds and record what you read:

```sh
golyze rule sample local/no_time_now
golyze feedback local/no_time_now internal/db/db.go:42 --useful
golyze feedback local/no_time_now internal/db/db.go:97 --not-useful --reason "a test fixes the clock here"
```

[`golyze rule sample`](cli-rule-sample.md) picks 30 findings from the existing code, the same ones each time, and [`golyze feedback`](cli-feedback.md) writes each judgment to a file of its own under `.golyze/feedback/`, to commit. The reasons of the wrong ones say how to narrow the rule. A change to what the rule detects ends the judgments from before it.

Before you raise the rule to `error`, see what the judgments say:

```sh
golyze rule stats local/no_time_now
```

Raise it when [`golyze rule stats`](cli-rule-stats.md) says that the rule meets the 10% bar. When it names the rule, narrow it by the reasons that it prints, and judge the sample again. `too few` asks for more judgments.

Judgments need no review. A team that lists `.golyze/` in `CODEOWNERS` can leave them out, with a line that names no owner after it:

```text
.golyze/               @your-org/lint-owners
**/.golyze/feedback/
```

## Style rules

A rule about style can turn out to be not worth failing runs. When you mark it with `style: true`, [`golyze rule demote`](cli-rule-demote.md) lowers it from `error` to `warning` once more than 10% of at least 30 judged findings are not useful. The mark is in `.golyze.yaml`, next to the level:

```yaml
rules:
  local/receivername:
    level: error
    style: true
```

- **Leave it off a rule about correctness or security.** Without the mark no number lowers a rule.
- **It changes nothing else**: neither what the rule finds, so it ends no judgment, nor the level.
- **golyze marks its built-in rules itself**, those about layout, naming, comments, the size of code, or the choice between forms that do the same. No mark means that a rule can also point at a bug, a vulnerability or a performance problem, or that this is in doubt. `golyze explain` shows the mark for all rules. The key is an error on a built-in rule and under `overrides`.
- Like a [premise](#premises), it is part of the value: a later entry for the rule, in a file that extends this one, replaces it. The rule is lowered only when every configuration that has it at `error` has the mark, and `golyze rule demote` names the entries without it.

## Renaming a rule

The ID of a rule is in its analyzer, in `.golyze.yaml`, in suppression comments, in the baseline and in the [judgments](#judging-what-a-rule-finds). [`golyze rule rename`](cli-rule-rename.md) changes all but the analyzer and [`go.vet` files](#move-a-rule-to-a-govet-file):

```sh
golyze rule rename local/no_time_now local/use_clock
```

golyze does not read `go.vet` files. Change the name in their `enable` and `disable` lines by hand, or `go test` fails with `has no member named` and the old name.

Change the `Name` of the analyzer first, and nothing else in the rules: any other edit, also of a comment that has the old name, ends the judgments of all of them. Write the name after `Name:` as a string, not as a constant, so that `golyze run --new` can tell that the rule is the same. After a merge with a branch that still had the old name, run the command once more.

## Move a rule to a go.vet file

With a [`go.vet` file](https://github.com/golang/go/issues/82464), `go test` runs analyzers that the repository chooses, and a finding fails the package before its tests run. A rule can move there when `golyze baseline` no longer lists it, or lists it only in rows marked `(off)`, `(premise)` or `(ignored)`: those are not findings that are left. The files are an experiment in Go 1.28, so set `GOEXPERIMENT=vetfiles` for every `go` command below. This was checked with Go 1.28 RC 1. [Adopt an analyzer](adopt-an-analyzer.md) shows the steps before this one.

First look at what would come back. Comments, `overrides`, `ignores` and options do not count in a `go.vet` file, and a rule with nothing left in golyze often has findings there:

```sh
golyze rule held local/errcheck
```

When it lists nothing, no options, and no line about opened files or places where the rule does not run, go on with the steps below. Otherwise:

- **Options:** set the same in an `init` function of the rules, for errcheck `errcheck.DefaultExcludedSymbols = append(…)`, or set the flags of the analyzer there, as [above](#use-a-published-one) for NilAway.
- **A directory** that `overrides` or `ignores` leaves out: put a second `go.vet` file there, with `disable ./... example.com/shop/rules.Analyzers[errcheck]`.
- **A comment at the one place that may do it**, such as a wrapper: write the exception into the rule.
- **Comments in many places, or generated files:** there is no way. Keep the rule in golyze.
- **Code where golyze does not run the rule**, in a line that starts with `not run in`: a `go.vet` file covers that too. Turn the rule on there first, or run golyze with the tags of the files, to see what it finds.
- **A rule that can open files by itself:** go on, and let `go test` in step 3 decide. The line names code that the rule has, not code that a run reaches. `go test` fails the package only when an analyzer does open a file other than the package's own, read an environment variable or change the directory. It then says `analysis of … failed: analyzers must not access files other than their inputs`, or the same about the variable or the directory: keep the rule in golyze. errcheck can move unless its option `exclude` names a file. bodyclose fails where it follows a function into another package, such as `net/http`, and opens its source. A rule that passes can still fail later, when new code or an option makes it open such a file. `golyze explain local/<name>` names the line too, so you can look before you fix the first finding.

One difference shows in no list. `go test` parses the files for a `go.vet` file without resolving identifiers, so that the field `Obj` of an `ast.Ident` is always nil. golyze resolves them. An analyzer that reads the field reports less or more after the move, without a message: with Go 1.28 RC 1, ineffassign finds nothing any more, and errorlint reports comparisons that it allows otherwise. Search the source of the analyzer for `.Obj`, on an identifier of the syntax tree and not on a type, and keep a rule that depends on it in golyze.

**Other modules below this one** need the same look. A `go.vet` file and `go test ./...` do not reach them, but a line of this `.golyze.yaml` can turn the rule on in them too, and `golyze baseline` here lists nothing of theirs. `golyze rule held` ends with a line that names them. For each, run `golyze baseline` and `golyze rule held` in it, and either follow the steps below there too or keep the rule on for it in a `.golyze.yaml` of its own.

Then:

1. Name the rule in a `go.vet` file at the root of the module. `Analyzers` is the list in `.golyze/rules/`, and the name in brackets is the rule's ID without `local/`. Here and below, `example.com/shop/rules` stands for the path on the `module` line of `.golyze/rules/go.mod`:

   ```text
   enable ./... example.com/shop/rules.Analyzers[errcheck]
   ```

2. Let `go test` find the module of the rules, in one of two ways:

   **With a workspace file**, which leaves `go.mod` as it is. Use it for a module that others import, and wherever the callers of `go test` can set `GOWORK`:

   ```text
   // .golyze/go.work
   go 1.27

   use (
   	..
   	./rules
   )
   ```

   The `go` line is at least that of both modules. Each `go test` then names the file:

   ```sh
   export GOWORK=$PWD/.golyze/go.work
   ```

   When `go` writes a `.golyze/go.work.sum` next to it, commit that too. A repository that has a `go.work` file already needs neither: run `go work use ./.golyze/rules` there. With a `vendor` directory, set `GOFLAGS=-mod=readonly` too.

   **With a `replace` in `go.mod`**, for a program that nobody imports. `go test` then needs no `GOWORK`:

   ```sh
   go mod edit -replace example.com/shop/rules=./.golyze/rules
   go mod tidy
   ```

   > [!WARNING]
   > Do not do this in a module that others import. The `go` line of your module, and with it that of each importer, rises to that of the rules, and `go list -m all` fails for them, because a `replace` counts only in the main module and nothing serves the module of the rules.

3. Run `go test ./...`, in each module that the rule moves in. When it passes, take the rule out of `.golyze.yaml`, unless a module below still needs it there, or keep it in both: golyze then still reports it in editors and in `golyze run`.

What changes with the move:

- **With a workspace file, `go test` with the experiment needs `GOWORK`, for everyone.** Without it, `go test` does not find the rules and fails. `go mod tidy` with the experiment fails too, with or without `GOWORK`, so run it without the experiment.
- **With a `replace`, `go mod tidy` needs the experiment, for everyone.** Without it, the command removes the requirement again, and the next `go test` with the experiment fails.
- **With a `replace`, `go.mod` changes.** It gets the dependencies of the rules, and its `go` line rises to that of `.golyze/rules/go.mod` when that is newer.
- **Findings that golyze held back come back,** as `golyze rule held` lists them. A `go.vet` file can only turn an analyzer off for a package or a directory tree, with `disable`.
- **Only `go test` runs it,** on the packages that you name. `go vet` and gopls do not.

## Sharing rules in a monorepo

Rules belong to the `.golyze.yaml` next to them. A configuration that extends another one by path gets its rules too:

```yaml
extends:
  - ../../.golyze.yaml
```

Two rules with the same ID are an error, so a module cannot replace a shared rule by accident.

## Share rules and levels between repositories

`extends` reads no configuration from a Go module. A module of the team can hold both parts: each repository imports the rules, and copies the configuration.

**The shared module**, such as `github.com/acme/golyze`, has the analyzers and a configuration file:

```go
// acme.go
package golyze

import (
	"golang.org/x/tools/go/analysis"

	"github.com/acme/golyze/noprint"
)

var Analyzers = []*analysis.Analyzer{noprint.Analyzer}
```

```yaml
# .golyze.yaml
extends:
  - golyze:recommended
rules:
  local/noprint: error
ignores:
  - "third_party/**"
```

**Each repository** takes the list, in a module of its own below `.golyze/rules/`:

```go
// .golyze/rules/rules.go
package rules

import "github.com/acme/golyze"

var Analyzers = golyze.Analyzers
```

```sh
cd .golyze/rules
go mod init example.com/shop/rules # only when there is no go.mod yet; not the path of a package of yours
go get github.com/acme/golyze@v1.0.0
go mod tidy
```

For a rule of the repository alone, `golyze rule new` and `golyze rule add` put a list of its own before the shared one: `append([]*analysis.Analyzer{NoTimeNow}, golyze.Analyzers...)`.

It copies the configuration to its root, commits it, and extends it. The globs in the file are relative to where the copy is. `go list` gives no directory for a module that is not downloaded, so `go mod download` comes first:

```sh
# at the root of the repository
set -e
(cd .golyze/rules && go mod download)
cp "$(cd .golyze/rules && go list -m -f '{{.Dir}}' github.com/acme/golyze)/.golyze.yaml" .golyze.base.yaml
chmod u+w .golyze.base.yaml
```

```yaml
# .golyze.yaml
extends:
  - ./.golyze.base.yaml
rules:
  local/noprint: warning # this repository differs here
```

**To update**, run `go get github.com/acme/golyze@v1.1.0` and `go mod tidy` in `.golyze/rules`, copy the file again with the commands above, and run `golyze run --new` before the commit (`--new=HEAD` in a repository without a remote). It lists what the new version turns off, but not what its analyzers detect less. A bot such as Renovate raises the version, but does not copy the file.

**When the new version renamed a rule**, `golyze run --new` says after the copy that the old ID went to `off`, or that it is an unknown rule. The diff of `.golyze.base.yaml` shows the new ID. Give it to what the repository has under the old one, its own configuration, comments, baseline and judgments:

```sh
golyze rule rename local/noprint local/nofmt
```

Do this before any `golyze baseline update`, which would record the old findings anew and leave the comments and judgments behind. For this change, `golyze run --new` goes on listing the old ID as `off`, and the renamed comments and baseline entries as new, because the name changed in another repository. That does not fail the run.

**In CI**, the same commands and a comparison find a forgotten copy. Without `set -e`, a copy that failed would pass:

```sh
set -e
(cd .golyze/rules && go mod download)
cp "$(cd .golyze/rules && go list -m -f '{{.Dir}}' github.com/acme/golyze)/.golyze.yaml" .golyze.base.yaml
git diff --exit-code .golyze.base.yaml
```

- **The code of the shared module runs in `golyze run`**, with the environment of the user or the CI job. A repository that needs only the levels can copy the file without the module.
- **A run needs access to the module** when the Go module cache has no copy of it, also when it is private.

See [Custom rules in the design doc](design.md#custom-rules) for the reasoning and the open questions.
