<p align="center">
  <img alt="" src="docs/brand/golyze-icon.svg#gh-light-mode-only" width="112" height="112">
  <img alt="" src="docs/brand/golyze-icon-dark.svg#gh-dark-mode-only" width="112" height="112">
</p>

<h1 align="center">golyze</h1>

<p align="center"><strong>Adopt Go analyzers step by step, in the loop of your coding agent.</strong></p>

<p align="center"><a href="#why-golyze">Why golyze?</a> · <a href="#installation">Installation</a> · <a href="#getting-started">Getting started</a> · <a href="docs/rules.md">Rules</a> · <a href="docs/README.md">Documentation</a> · <a href="#roadmap">Roadmap</a></p>

<p align="center">
  <picture>
    <source media="(max-width: 767px)" srcset="docs/assets/agent-loop-phone.svg">
    <img alt="An agent edits token.go, golyze reports a call that breaks the repository's own rule, the agent fixes it, and the next run reports nothing new" src="docs/assets/agent-loop.svg" width="100%">
  </picture>
</p>

> [!IMPORTANT]
> golyze is pre-release software. Anything marked *(planned)* does not work yet, and the [roadmap](#roadmap) lists it. Everything else works in a build from `main`.

golyze is where a repository adopts analyzers step by step, next to `go vet` and inside the edit loop of a coding agent. You turn an analyzer on before the old code is clean, golyze reports only what a change adds, and the old violations shrink with the changes that touch them.

## Highlights

- **Reports what your change added.** Old violations stay out of the way, so a rule can start working before the code is clean.
- **Any analyzer, next to a few built-in rules.** golyze has the rules of vet and staticcheck, with [every rule on one page](docs/rules.md). One command adds a published [`go/analysis`](https://pkg.go.dev/golang.org/x/tools/go/analysis) analyzer, and your own need no golyze-specific API.
- **Fast enough to run on every edit.** 0.03 to 0.29 seconds after a small edit to one file ([benchmarks](docs/benchmarks.md)).
- **Says what to do next.** One line per issue, with a hint on what to use instead when the rule has one.

## Why golyze?

Coding agents write Go in a loop: edit, check, fix. A check helps most inside that loop, where a mistake costs one more edit instead of a review comment. An agent also acts on everything that a tool prints, so old findings next to new ones send it to code that nobody asked it to change.

Go has good checks for code that is clean. golyze is for getting there:

| You have | Use |
|---|---|
| The checks that come with Go, and nothing to add | `go vet`, which you should keep in any case. `go test` runs a part of it |
| Analyzers of your own whose findings are all fixed | A [`go.vet` file](https://github.com/golang/go/issues/82464), which the Go team is working on. It adds analyzers to `go test`, where every finding fails the test |
| Analyzers that still find something in old code, or that you are trying out | golyze |

An analyzer that has nothing left to find can stay in golyze or move to a `go.vet` file. It is the same Go code in both.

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

In a Go module, [`golyze init`](docs/cli.md#golyze-init) writes `golyze.yaml` and the instructions that have Claude Code, Codex and other agents run golyze, and records the findings that are there:

```sh
golyze init
```

It leaves the configuration of another linter, such as golangci-lint, as it is, and both can run side by side.

Then lint your module:

```sh
golyze run                # everything
golyze run --new          # only what your change added
golyze run --fix          # apply safe fixes; add --diff to only see them
```

It prints a line per issue, with a hint below when the rule has one, and last how the run ended:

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
next: add local/errcheck: shadow under rules in golyze.yaml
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

**3. Turn it on.** Set it to `error` in `golyze.yaml`, and record the old findings in the [baseline](docs/configuration.md#old-violations), one file for each rule:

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

**5. Finish it.** `golyze baseline` lists what is left of each rule. When the file of a rule is gone, all of the code follows it.

### With a coding agent

`golyze init` adds this line to `AGENTS.md`. Add it by hand to any other file that your agent reads:

```md
- After changing Go code, lint it with golyze and fix what it reports: `golyze skill get golyze` says how.
```

With `--new`, the agent sees only the issues it added, not the ones that were there before. [`golyze skill get golyze`](docs/cli.md#golyze-skill) prints instructions for the version you have installed. They also tell the agent to ask you before it adds a suppression or weakens a rule. Another skill has it [turn conventions into rules](docs/custom-rules.md).

## Rules

**[All rules](docs/rules.md)** are on one page, with what each reports.

- **On without a configuration:** about 140 rules that are rarely wrong in any Go repository, on mistakes and on Go's own idioms, from staticcheck, govet and modernize, and a rule against `//nolint` and the other comments that golyze does not honor. [The preset](docs/configuration.md#the-preset) says how they are chosen.
- **An analyzer that golyze does not have:** `golyze rule add` with its package. See [Custom rules](#custom-rules).
- **A single built-in rule:** give it a level under `rules`.

```sh
golyze rule list                    # the rules of the version you have installed
golyze explain staticcheck/SA4006   # what a rule checks, its options and its level
```

## Configuration

golyze reads `golyze.yaml`. Every rule has an ID of the form `linter/check`.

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

To accept a single finding, write a [`//golyze:ignore`](docs/configuration.md#suppressions) comment that names the rule and gives the reason. See [Configuration](docs/configuration.md) for levels, the preset and options per file.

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

Then turn them on in `golyze.yaml`:

```yaml
rules:
  local/ctxfirst: error
  local/nilaway: warning
```

- **Nothing to rewrite.** An analyzer needs no golyze code in it, so it also works in other `go/analysis` drivers, and you test it with `analysistest`.
- **Versions live in `go.mod`.** The directory is a Go module of its own, so Dependabot and Renovate can update it.
- **No second pass.** golyze builds the analyzers in, and they share its type checking and cache.

See [Custom rules](docs/custom-rules.md) for writing one, its tests, hints and fixes, and [premises](docs/custom-rules.md#premises), with which golyze tells you when a rule is no longer needed.

## Roadmap

| Step | Status |
|---|---|
| `0.1.0`, the first release for general use | Planned |
| Analyzers enabled in `go.vet` files | Later |
| [Shared configurations](https://github.com/golyze/golyze/issues/84) | Later |

## Documentation

- [Rules](docs/rules.md), [Command line](docs/cli.md), [Configuration](docs/configuration.md), [Custom rules](docs/custom-rules.md), [Editors](docs/editors.md) and [Benchmarks](docs/benchmarks.md)
- [Design](docs/design.md): goals, architecture and open questions
- [Everything else](docs/README.md)

## Contributing

Bug reports and issues are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) for the development setup.

## License

Copyright (c) 2026 wadackel

golyze is licensed under the [MIT license](LICENSE). The code of other projects that it contains stays under their own licenses, listed in [Third-party licenses](docs/third-party-licenses.md).
