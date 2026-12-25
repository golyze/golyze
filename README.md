<p align="center">
  <img alt="" src="docs/brand/golyze-icon.svg#gh-light-mode-only" width="112" height="112">
  <img alt="" src="docs/brand/golyze-icon-dark.svg#gh-dark-mode-only" width="112" height="112">
</p>

<h1 align="center">golyze</h1>

<p align="center"><strong>A fast Go linter built for AI coding agents.</strong></p>

<p align="center"><a href="#why-golyze">Why golyze?</a> · <a href="#installation">Installation</a> · <a href="#getting-started">Getting started</a> · <a href="docs/rules.md">Rules</a> · <a href="docs/README.md">Documentation</a> · <a href="#roadmap">Roadmap</a></p>

<p align="center">
  <picture>
    <source media="(max-width: 767px)" srcset="docs/assets/agent-loop-phone.svg">
    <img alt="An agent edits token.go, golyze reports a call that breaks the repository's own rule, the agent fixes it, and the next run reports nothing new" src="docs/assets/agent-loop.svg" width="100%">
  </picture>
</p>

> [!IMPORTANT]
> golyze is pre-release software. Anything marked *(planned)* does not work yet, and the [roadmap](#roadmap) lists it. Everything else works in a build from `main`.

## Highlights

- **Fast enough to run on every edit.** 0.03 to 0.29 seconds after a small edit to one file, and 16 to 76 times faster than golangci-lint in CI with empty caches ([benchmarks](docs/benchmarks.md)).
- **Reports what your change added.** Old violations stay out of the way, so a rule can be turned on before the code is clean.
- **The linters you already use.** Over 100 of golangci-lint's linters, with [every rule on one page](docs/rules.md), and a command that converts the ones you enabled and their settings. With the default linters, the results are the same on 19 open source repositories, apart from what `//nolint` comments hide.
- **Says what to do next.** One line per issue, with a hint on what to use instead when the rule has one.
- **Built on `go/analysis`.** Your own analyzers and published ones run next to the built-in linters, with no golyze-specific API to learn.

## Why golyze?

Coding agents write Go in a loop: edit, check, fix. A linter helps most inside that loop, where a mistake costs one more edit instead of a review comment. Go already has good checks. golyze exists to make them work there.

### go vet

`go vet` comes with Go, and you should keep it. golyze runs vet's analyzers too, next to many others.

The Go team is also working on [`go.vet` files](https://github.com/golang/go/issues/82464), which let a repository add its own analyzers to `go test`. Every finding there fails the test, so old violations have to be fixed first. golyze will read the same files and report only what a change adds *(planned)*, so a rule can start working before the code is clean.

### golangci-lint

golangci-lint brought Go's linters together, and golyze builds on that work. It runs the same linters, and it is meant to replace golangci-lint in your setup: `golyze migrate golangci-lint` carries over the configuration and rewrites `//nolint` comments, which golyze itself does not honor.

What differs is how it runs. golangci-lint compiles every dependency to learn its types. golyze type-checks from source in one process, and after an edit it checks again only what the edit can affect. Linting lazygit in CI with empty caches takes 1.1 seconds instead of 36.8.

### Coding agents

An agent runs a linter far more often than a person does, and acts on everything it prints. So golyze answers in a fraction of a second, keeps each issue short and, with `--new`, leaves out the violations that were there before. It prints the same for an agent and a person, and its last line says how the run ended, so output that was cut shows.

## Installation

The `0.0.x` releases try out the release process, and `0.1.0` will be the first for general use. They run on macOS and Linux, on arm64 and amd64, and need the `go` command:

| With | Run |
|---|---|
| [Homebrew](https://brew.sh) | `brew install golyze/tap/golyze` |
| [mise](https://mise.jdx.dev) | `mise use github:golyze/golyze` |
| [Nix](https://nixos.org) | `nix profile add github:golyze/golyze/nix` |

By default, mise waits a day before it offers a new release. In a flake, use `github:golyze/golyze/nix` as the input and its `packages.<system>.default`.

[Go rules](docs/custom-rules.md) do not work in the releases yet. For them, build golyze from source with Go 1.27 or later:

```sh
git clone https://github.com/golyze/golyze && cd golyze
go install ./cmd/golyze
```

## Getting started

In a Go module without golangci-lint, [`golyze init`](docs/cli.md#golyze-init) writes `golyze.yaml` and the instructions that have Claude Code, Codex and other agents run golyze, and records the findings that are there, so that only new ones are reported:

```sh
golyze init
```

Coming from golangci-lint, see first what golyze reports with your configuration. `--dry-run` writes nothing. Without it, golyze writes `golyze.yaml`, turns `//nolint` comments into `//golyze:ignore` comments that name the exact rules, records the findings that remain in a [baseline](docs/configuration.md#old-violations), and leaves `.golangci.yml` as it is. Both list what could not be converted, such as some exclusions by message text, whose findings come back:

```sh
golyze migrate golangci-lint --dry-run
golyze migrate golangci-lint
```

Then lint your module:

```sh
golyze run                # everything
golyze run --new          # only what your change added
golyze run --fix          # apply safe fixes; add --diff to only see them
```

It prints a line per issue, a hint when the rule has one, and last how the run ended:

```console
$ golyze run
token/token.go:11:9: error: Do not call time.Now. (local/no-time-now)
	hint: Use clock.Now so tests can control time.
token/token.go:16:14: error: printf: fmt.Printf format %d has arg id of wrong type string (govet/printf)
golyze: fail: 2 errors in 1 package
```

If the module has old violations, record them once and commit the file. From then on, `golyze run` fails only on what exceeds this [baseline](docs/configuration.md#old-violations):

```sh
golyze baseline record
```

### With a coding agent

Add one line to `AGENTS.md` or `CLAUDE.md`:

```md
Before you finish, run `golyze run --new` and fix what it reports. `golyze skill get golyze` says how.
```

With `--new`, the agent sees only the issues it added, not the ones that were there before. [`golyze skill get golyze`](docs/cli.md#golyze-skill) prints instructions for the version you have installed. They also tell the agent to ask you before it approves a suppression or weakens a rule. Two more skills have it [move the repository from golangci-lint](docs/configuration.md#moving-from-golangci-lint) and [turn conventions into rules](docs/custom-rules.md).

## Rules

**[All rules](docs/rules.md)** are on one page, with what each reports. To see which of the linters you use now are missing, run `golyze migrate golangci-lint --dry-run`, which names them.

- **On without a configuration:** about 150 rules that are rarely wrong in any Go repository, on mistakes and on Go's own idioms, mostly from staticcheck, govet and modernize, and a rule against `//nolint` and the other comments that golyze does not honor. [Presets](docs/configuration.md#presets) says how they are chosen. errcheck and unused are not among them.
- **A whole linter:** add its preset, such as `golyze:gosec`, to `extends` in `golyze.yaml`.
- **A single rule:** give it a level under `rules`.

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
  gocyclo/high-complexity: { level: warning, options: { min-complexity: 15 } }
  local/ctxfirst: error         # a rule of your own

overrides:
  - files: ["**/*_test.go"]
    rules:
      gocyclo/high-complexity: off

ignores:
  - "internal/gen/**"
```

To accept a single finding, write a [`//golyze:ignore`](docs/configuration.md#suppressions) comment that names the rule and gives the reason. See [Configuration](docs/configuration.md) for levels, presets and options per file.

## Custom rules

A golyze rule is a [`go/analysis`](https://pkg.go.dev/golang.org/x/tools/go/analysis) analyzer, the same kind that `go vet`, gopls and golangci-lint run. Write one for your repository or import a published one, and list it in `.golyze/rules/`:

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

### Pattern rules

For a simple ban, a few lines of YAML are enough:

```yaml
# .golyze/rules/no-time-now.yaml
message: Do not call time.Now.
hint: Use clock.Now so tests can control time.
pattern: time.Now()
```

See [Custom rules](docs/custom-rules.md) for conditions on types, options, tests, and [premises](docs/custom-rules.md#premises), with which golyze tells you when a rule is no longer needed.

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

golyze is licensed under the [GNU General Public License, version 3 only](LICENSE) (`GPL-3.0-only`). The code of other projects that it contains stays under their own licenses, listed in [Third-party licenses](docs/third-party-licenses.md).
