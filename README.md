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
- **Fast enough to run on every edit.** Less than 0.4 seconds after a small edit to one file, in each of 19 open source repositories ([benchmarks](https://golyze.dev/benchmarks)).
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

[Install golyze](#installation), and tell your coding agent:

```text
Run `golyze skill get golyze-setup` and follow it to set up golyze in this repository.
```

It writes a first `.golyze.yaml` and looks at the repository. Then it proposes what to fix, how your team and CI get golyze, and what to tell agents, and waits for your answer.

### By hand

[`golyze init`](https://golyze.dev/cli#golyze-init) writes a first `.golyze.yaml`, for the Go module that you are in or, at the root of a repository with several, for all of them. Look at what the code breaks, fix what you want to fix now, and record the rest:

```sh
golyze init
golyze run                # what the code breaks
golyze baseline update    # record what is left, so that golyze run passes
```

Commit `.golyze.yaml` and `.golyze`. Where the modules need another command, such as in a [repository with several](https://golyze.dev/configuration#several-modules), `golyze init` prints it.

golyze leaves the configuration of another linter, such as golangci-lint, as it is, and both can run side by side. If the other linter stays, list its comments in the option [`allow`](https://golyze.dev/configuration#comments-of-other-tools) of `golyze/foreign-suppression` before you record, or each new `//nolint` fails `golyze run`. [golyze for golangci-lint users](https://golyze.dev/golangci-lint) says which checks of golangci-lint golyze has, and which it lacks.

### Lint your module

```sh
golyze run                # everything
golyze run --new          # only what your change added
golyze run --fix          # apply safe fixes; add --diff to only see them
```

Each covers the whole module from any directory in it, or [all modules](https://golyze.dev/configuration#several-modules) at the root of a workspace without a `go.mod`. Add paths to cover less, such as `./...` for the current directory and below.

It prints a line per issue, and last how the run ended:

```console
$ golyze run
token/token.go:11:7: error: do not call time.Now: take the time as an argument (local/no_time_now)
token/token.go:16:14: error: printf: fmt.Printf format %d has arg id of wrong type string (govet/printf)
golyze: fail: 2 errors in 3 packages
```

### Adopt an analyzer

An analyzer can start working while old code still breaks it:

1. **Add it** with `golyze rule add <package>`.
2. **Look at what it finds** with `golyze rule sample`. At level `shadow`, it fails nothing.
3. **Turn it on** at level `error`, and record the old findings in the baseline. New code has to follow the rule from now on.
4. **Fix the old findings** at your own pace. `golyze baseline` lists what is left.
5. **Move it to `go test`** with a `go.vet` file once nothing is left, or keep it in golyze.

```console
$ golyze baseline update
local/errcheck: 4 more
golyze: pass: the record matches the code
$ golyze run
golyze: pass: 0 findings in 2 packages; 4 in the baseline not shown
```

[Adopt an analyzer](https://golyze.dev/adopt-an-analyzer) goes through each step with errcheck.

### With a coding agent

A skill tells Claude Code, Codex and other agents when to run golyze. Install it with [`gh skill`](https://cli.github.com/manual/gh_skill), once for each directory that your agents read:

```sh
gh skill install golyze/golyze golyze --agent claude-code   # .claude/skills
gh skill install golyze/golyze golyze --agent codex         # .agents/skills, which Cursor, Gemini CLI and others read too
```

[Install the skill](https://golyze.dev/cli#install-the-skill) says how to update it, and how to install it without `gh`.

For agents without skills, add this line to the file with their instructions, such as `AGENTS.md`:

```md
- After changing Go code, lint it with golyze and fix what it reports: `golyze skill get golyze` says how.
```

With `--new`, the agent sees only the issues it added, not the ones that were there before. [`golyze skill get golyze`](https://golyze.dev/cli#golyze-skill) prints instructions for the version you have installed. They also tell the agent to ask you before it adds a suppression or weakens a rule. Another skill has it [turn conventions into rules](https://golyze.dev/custom-rules).

## Rules

**[All rules](https://golyze.dev/rules)** are on one page, with what each reports.

- **On without a configuration:** 50 rules about mistakes, each shown in a program that goes wrong, from staticcheck, govet and golyze itself, and a rule against `//nolint` and the other comments that golyze does not honor. `golyze:modern` adds the rules of `go fix`. [Presets](https://golyze.dev/configuration#presets) says how they are chosen.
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
  - golyze:recommended          # rules about mistakes, and no //nolint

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

To accept a single finding, write a [`//golyze:ignore`](https://golyze.dev/configuration#suppressions) comment that names the rule and gives the reason. See [Configuration](https://golyze.dev/configuration) for levels, presets and options per file.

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

- [golyze.dev](https://golyze.dev): [Rules](https://golyze.dev/rules), [Command line](https://golyze.dev/cli), [Configuration](https://golyze.dev/configuration), [Adopt an analyzer](https://golyze.dev/adopt-an-analyzer), [Custom rules](https://golyze.dev/custom-rules), [Editors](https://golyze.dev/editors) and [Benchmarks](https://golyze.dev/benchmarks)
- [Design](docs/design.md): goals, architecture and open questions
- [Everything else](docs/README.md)

## Contributing

Bug reports and issues are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) for the development setup.

## License

Copyright (c) 2026 wadackel

golyze is licensed under the [MIT license](LICENSE). The code of other projects that it contains stays under their own licenses, listed in [Third-party licenses](docs/third-party-licenses.md).
