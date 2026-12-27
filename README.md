<p align="center">
  <img alt="" src="docs/brand/golyze-icon.svg#gh-light-mode-only" width="112" height="112">
  <img alt="" src="docs/brand/golyze-icon-dark.svg#gh-dark-mode-only" width="112" height="112">
</p>

<h1 align="center">golyze</h1>

<p align="center"><strong>Go linter for AI agents: adopt analyzers gradually, then move them into go test</strong></p>

<p align="center">
  <a href="https://github.com/golyze/golyze/actions/workflows/ci.yaml?query=branch%3Amain"><img alt="CI status of main" src="https://img.shields.io/github/check-runs/golyze/golyze/main?label=CI&amp;style=flat-square&amp;labelColor=3b434d"></a>
  <a href="https://github.com/golyze/golyze/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/golyze/golyze?style=flat-square&amp;labelColor=3b434d&amp;color=646c76"></a>
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/github/license/golyze/golyze?style=flat-square&amp;labelColor=3b434d&amp;color=646c76"></a>
</p>

<p align="center"><a href="#why-golyze">Why golyze?</a> · <a href="#installation">Installation</a> · <a href="#getting-started">Getting started</a> · <a href="https://golyze.dev/rules">Rules</a> · <a href="https://golyze.dev">Documentation</a> · <a href="#roadmap">Roadmap</a></p>

<p align="center">
  <picture>
    <source media="(max-width: 767px)" srcset="docs/assets/agent-loop-phone.svg">
    <img alt="An agent edits store.go, golyze reports a call that breaks the repository's own rule, the agent fixes it, and golyze and the tests pass" src="docs/assets/agent-loop.svg" width="100%">
  </picture>
</p>

> [!IMPORTANT]
> golyze is pre-release software. Anything marked *(planned)* does not work yet, and the [roadmap](#roadmap) lists it. Everything else works in a build from `main`.

The Go team is working on [`go.vet` files](https://github.com/golang/go/issues/82464), with which `go test` runs the analyzers that a repository chooses. Go 1.28 RC 1 has them as an experiment. golyze does two things around them:

- **It gets a repository there.** You turn an analyzer on while old code still breaks it, and only what a change adds fails. Once nothing is left, the analyzer can move to a `go.vet` file, with its Go code unchanged.
- **It covers what those files leave out,** such as accepting a single finding or setting an analyzer's options, and it is fast enough for a coding agent to run on every edit.

## Highlights

- **Reports what your change added.** Old violations stay out of the way, so a rule can start working before the code is clean.
- **Any analyzer, next to a few built-in rules.** golyze has the rules of vet and staticcheck, with [every rule on one page](https://golyze.dev/rules). One command adds a published [`go/analysis`](https://pkg.go.dev/golang.org/x/tools/go/analysis) analyzer, and your own need no golyze-specific API.
- **Fast enough to run on every edit.** 0.04 to 0.35 seconds after a small edit to one file ([benchmarks](https://golyze.dev/benchmarks)).
- **Says what to do next.** One line per issue, and last how the run ended. `golyze explain <rule>` says more about a rule.

## Why golyze?

`go test` already runs a part of `go vet`, and stops before the tests when that finds a mistake. A `go.vet` file adds analyzers of your choice to this step. People and coding agents run `go test` all the time, so a mistake costs one more edit instead of a review comment.

This works for an analyzer whose findings are all fixed. Until then, one old finding is enough to keep the tests of its package from running. An agent also acts on everything that a tool prints, so old findings next to new ones send it to code that nobody asked it to change.

| | `go.vet` file | golyze |
|---|---|---|
| Old violations | Fail the package before its tests run. `disable` turns the analyzer off for a whole package, new code included | Stay in a [baseline](https://golyze.dev/configuration#old-violations), and only new ones fail |
| Only what a change added | No | `golyze run --new` |
| Accepting a single finding | No | A [comment](https://golyze.dev/configuration#suppressions) with the reason |
| Options of an analyzer | Only in its Go code | In `.golyze.yaml` |
| Advice, such as simpler code | Not meant for it, since every finding fails | Level `warning` |
| Where it runs | `go test`, on the packages that you test | `golyze run`, on the whole module, and in [editors](https://golyze.dev/editors) |
| Checks that a library brings for its users | Yes, the library's own `go.vet` file turns them on | No |

The left column is how Go 1.28 RC 1 behaves with `GOEXPERIMENT=vetfiles`, and can still change. The command `go vet` does not read `go.vet` files.

## Installation

The `0.0.x` releases try out the release process, and `0.1.0` will be the first for general use. They run on macOS and Linux, on arm64 and amd64, and need the `go` command:

| With | Run |
|---|---|
| [Homebrew](https://brew.sh) | `brew install golyze/tap/golyze` |
| [mise](https://mise.jdx.dev) | `mise use github:golyze/golyze` |
| [Nix](https://nixos.org) | `nix profile add github:golyze/golyze/nix` |

By default, mise waits a day before it offers a new release. In a flake, use `github:golyze/golyze/nix` as the input and its `packages.<system>.default`.

To build golyze from source, use Go 1.27 or later:

```sh
git clone https://github.com/golyze/golyze && cd golyze
go install ./cmd/golyze
```

## Getting started

In a Go module, [`golyze init`](https://golyze.dev/cli#golyze-init) writes `.golyze.yaml` and the instructions that have Claude Code, Codex and other agents run golyze, and records the findings that are there:

```sh
golyze init
```

It leaves the configuration of another linter, such as golangci-lint, as it is, and both can run side by side. If the other linter stays, list its comments in the option [`allow`](https://golyze.dev/configuration#comments-of-other-tools) of `golyze/foreign-suppression`, or each new `//nolint` fails `golyze run`.

Then lint your module:

```sh
golyze run                # everything
golyze run --new          # only what your change added
golyze run --fix          # apply safe fixes; add --diff to only see them
```

It prints a line per issue, and last how the run ended:

```console
$ golyze run
token/token.go:11:7: error: do not call time.Now: take the time as an argument (local/no_time_now)
token/token.go:16:14: error: printf: fmt.Printf format %d has arg id of wrong type string (govet/printf)
golyze: fail: 2 errors in 3 packages
```

### Adopt an analyzer

This takes [errcheck](https://github.com/kisielk/errcheck), which reports errors that nobody checks, from the first look to the end.

**1. Add it.** golyze puts it into `.golyze/rules/`, a Go module of its own:

```console
$ golyze rule add github.com/kisielk/errcheck/errcheck
added errcheck.Analyzer v1.30.0 to .golyze/rules/rules.go
next: add local/errcheck: shadow under rules in .golyze.yaml
```

**2. Look at what it finds.** At `shadow`, a rule fails nothing. `golyze rule sample` prints its findings with their code, to judge whether they are worth fixing:

```console
$ golyze rule sample local/errcheck
api/api.go:13:9: local/errcheck: unchecked error
        w.Write([]byte("ok"))
    }
...
4 of 4 findings, 0 judged
```

**3. Turn it on.** Set it to `error` in `.golyze.yaml`, and record the old findings in the [baseline](https://golyze.dev/configuration#old-violations), one file for each rule:

```console
$ golyze baseline update
local/errcheck: 4 more
golyze: pass: the record matches the code
$ golyze run
golyze: pass: 0 findings in 2 packages; 4 in the baseline not shown
```

**4. Go on with your work.** From now on, new code has to follow the rule. A change that fixes an old finding lowers the record with the same command, which refuses to record what the change wrote:

```console
$ golyze baseline update
store/store.go:24:14: error: unchecked error (local/errcheck)
	not recorded, since this change wrote the code
	next: fix the code, or add a //golyze:ignore comment with a reason
local/errcheck: 1 fewer
golyze: fail: 1 finding was not recorded
```

**5. Finish it.** `golyze baseline` lists what is left of each rule, and with `--findings` where. When the analyzer offers fixes, `--recorded` applies them to old findings too:

```sh
golyze baseline --rules local/errcheck                 # how many in which directory
golyze baseline --rules local/errcheck --findings api/... # each with its line
golyze run --rules local/errcheck --fix-suggestions --recorded api/...
golyze baseline update
```

When the file of a rule is gone, all of the code follows it, except where `golyze baseline update --drop-off-rules` dropped the record of files where the rule is off.

**6. Move it to `go test`, or keep it.** A rule with nothing left can stay in golyze or move to a `go.vet` file. `golyze rule held local/errcheck` lists what golyze holds back of it because of comments and `.golyze.yaml`, which the file does not know. The Go code of the rule stays the same:

```text
// go.vet
enable ./... example.com/shop/rules.Analyzers[errcheck]
```

```console
$ GOEXPERIMENT=vetfiles go test ./...
?   	example.com/shop/api	[no test files]
# example.com/shop/store [example.com/shop/store.test]
store/store.go:8:11: unchecked error
go.vet:1:1: 	from analyzer "errcheck" (example.com/shop/rules.Analyzers[errcheck]), enabled here
FAIL	example.com/shop/store [build failed]
FAIL
```

For now, Go reads these files only with `GOEXPERIMENT=vetfiles` set, and a `go mod tidy` without it removes the rules from `go.mod` again. Most repositories should wait with this step until the experiment is over. [Move a rule to a go.vet file](https://golyze.dev/custom-rules#move-a-rule-to-a-govet-file) has the commands, what to do about findings that come back, and which analyzers cannot move, since `go test` lets none open files by itself.

### With a coding agent

`golyze init` adds this line to `AGENTS.md`. Add it by hand to any other file that your agent reads:

```md
- After changing Go code, lint it with golyze and fix what it reports: `golyze skill get golyze` says how.
```

With `--new`, the agent sees only the issues it added, not the ones that were there before. [`golyze skill get golyze`](https://golyze.dev/cli#golyze-skill) prints instructions for the version you have installed. They also tell the agent to ask you before it adds a suppression or weakens a rule. Another skill has it [turn conventions into rules](https://golyze.dev/custom-rules).

## Rules

**[All rules](https://golyze.dev/rules)** are on one page, with what each reports.

- **On without a configuration:** about 140 rules that are rarely wrong in any Go repository, on mistakes and on Go's own idioms, from staticcheck, govet and modernize, and a rule against `//nolint` and the other comments that golyze does not honor. [The preset](https://golyze.dev/configuration#the-preset) says how they are chosen.
- **An analyzer that golyze does not have:** `golyze rule add` with its package. See [Custom rules](#custom-rules).
- **A single built-in rule:** give it a level under `rules`.

```sh
golyze rule list                    # the rules of the version you have installed
golyze explain staticcheck/SA4006   # what a rule checks, its options and its level
```

## Configuration

golyze reads `.golyze.yaml`. Every rule has an ID of the form `linter/check`.

```yaml
extends:
  - golyze:recommended          # rules that are rarely wrong, and no //nolint

rules:
  govet/shadow: { level: warning, options: { ignore-names: [err] } }
  local/ctxfirst: error         # a rule of your own

overrides:
  - files: ["**/*_test.go"]
    rules:
      govet/shadow: off

ignores:
  - "internal/gen/**"
```

To accept a single finding, write a [`//golyze:ignore`](https://golyze.dev/configuration#suppressions) comment that names the rule and gives the reason. See [Configuration](https://golyze.dev/configuration) for levels, the preset and options per file.

## Custom rules

A golyze rule is a [`go/analysis`](https://pkg.go.dev/golang.org/x/tools/go/analysis) analyzer, the same kind that `go vet` and gopls run. Write one for your repository or import a published one, and list it in `.golyze/rules/`:

```go
// .golyze/rules/rules.go
package rules

import (
	"example.com/shop/rules/ctxfirst" // your own
	"go.uber.org/nilaway"             // published
	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{
	ctxfirst.Analyzer,
	nilaway.Analyzer,
}
```

Then turn them on in `.golyze.yaml`:

```yaml
rules:
  local/ctxfirst: error
  local/nilaway: warning
```

- **Nothing to rewrite.** An analyzer needs no golyze code in it, so it also works in other `go/analysis` drivers, and you test it with `analysistest`.
- **Versions live in `go.mod`.** The directory is a Go module of its own, so Dependabot and Renovate can update it.
- **No second pass.** golyze builds the analyzers in, and they share its type checking and cache.

See [Custom rules](https://golyze.dev/custom-rules) for writing one, its tests, message and fixes, and [premises](https://golyze.dev/custom-rules#premises), with which golyze tells you when a rule is no longer needed.

## Roadmap

| Step | Status |
|---|---|
| `0.1.0`, the first release for general use | Planned |
| Run the analyzers that `go.vet` files enable, once Go has the files without an experiment | Later |

## Documentation

- [golyze.dev](https://golyze.dev): [Rules](https://golyze.dev/rules), [Command line](https://golyze.dev/cli), [Configuration](https://golyze.dev/configuration), [Custom rules](https://golyze.dev/custom-rules), [Editors](https://golyze.dev/editors) and [Benchmarks](https://golyze.dev/benchmarks)
- [Design](docs/design.md): goals, architecture and open questions
- [Everything else](docs/README.md)

## Contributing

Bug reports and issues are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) for the development setup.

## License

Copyright (c) 2026 wadackel

golyze is licensed under the [MIT license](LICENSE). The code of other projects that it contains stays under their own licenses, listed in [Third-party licenses](docs/third-party-licenses.md).
