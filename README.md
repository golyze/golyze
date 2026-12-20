<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/golyze-wordmark-white.svg">
    <img alt="golyze" src="docs/brand/golyze-wordmark.svg" height="64">
  </picture>
</h1>

A fast Go linter built for AI coding agents. The name joins *Go* and *analyze*.

> [!WARNING]
> golyze is at the design and prototype stage. It does not lint anything yet.

## Goals

- **Fast enough to run on every edit.** A cold run in CI (empty caches) at least 10 times faster than golangci-lint, and a cold run on a developer machine (warm Go build cache) no slower than guff, by type-checking dependencies from source instead of compiling export data, and by caching with early cutoff. Both are measured on a [pinned corpus of real repositories](bench/README.md).
- **Output that tells an agent what to do next.** Every rule carries why the code is wrong and what to use instead. Fixes are labeled by how safe they are to apply.
- **Close the loopholes.** New suppression comments, suppressions without a reason, config changes that weaken rules, and changes to what a repository rule detects are reported as diagnostics until a person approves them.
- **Repository-specific rules without a build.** Pattern rules with type conditions under `.golyze/rules/`. Go-authored rules and third-party go/analysis analyzers, imported in a Go module there, run in a Go worker.
- **Easy adoption.** Covers golangci-lint's built-in linters, migrates `.golangci.yml`, and supports per-file overrides, shared configs, and a baseline of existing violations.

See [docs/design.md](docs/design.md) for the design, the measurements behind it, and the open questions.

## Usage

> [!NOTE]
> The command line is a draft and is not implemented yet.

```sh
golyze run ./...                    # lint packages; with no arguments, ./...
golyze run internal/order/price.go  # lint one file (its whole package is loaded)
golyze run --fix                    # apply safe fixes (also --fix-suggestions, --fix-dangerously)
golyze run --changed                # lint the files changed since the merge base
golyze explain govet/printf         # what a rule checks and what to do instead
golyze migrate golangci-lint        # create golyze.yaml from .golangci.yml
golyze init                         # golyze.yaml, agent hook configuration, and the agent skill
```

- **Exit codes:** `0` no `error` diagnostics, `1` `error` diagnostics, `2` usage or configuration error, `3` golyze could not analyze.
- **Output:** `--format text|agent|json|sarif|github`. When an AI agent runs golyze, the default is `agent`: one line per diagnostic, with a hint and a cap on the count.
- **Instructions for agents:** `golyze skill get <name>` prints usage instructions that match the installed version. `golyze init` adds a skill that points agents to it.

See [Command line in the design doc](docs/design.md#command-line) for the full list of commands and the reasoning.

## Configuration

> [!NOTE]
> The configuration format is a draft and is not implemented yet.

golyze reads `golyze.yaml`. Rules are keyed by rule IDs of the form `linter/check`.

```yaml
extends:
  - golyze:recommended                       # golangci-lint's default linters
  - github.com/acme/go-lint-config@v1.4.0  # a shared config from a Go module

rules:
  govet/printf: error
  staticcheck/ST1000: off
  gocyclo/complexity: { level: warn, options: { max: 15 } }
  local/no-direct-sql: shadow              # a rule in .golyze/rules/, recorded but not shown

overrides:
  - files: ["**/*_test.go"]
    rules:
      errcheck/unchecked-error: off

ignores:
  - "internal/gen/**"
```

- **Levels:** `off`, `shadow` (record only), `warn`, `error`.
- **Order:** `extends` from left to right, then `rules`, then matching `overrides`. A later value replaces an earlier one entirely, so a file shows the full value of every rule it sets.
- **Presets instead of categories:** `golyze:recommended`, `golyze:<linter>`, and `golyze:<linter>/all` enable rules in groups.
- **Nested configs:** each file uses its nearest `golyze.yaml`. Nothing is inherited from parent directories unless the nested config extends the parent by path.
- **Strict:** unknown rule IDs and keys are errors, and changes that weaken the config (lowering a level, adding to `ignores`, adding a config file) are reported as diagnostics.
- **Migration:** `.golangci.yml` is converted to `golyze.yaml`. Exclusions that cannot be expressed go into a baseline of existing violations.

See [Configuration in the design doc](docs/design.md#configuration) for the reasoning and the open questions.

## Suppressions

> [!NOTE]
> Suppression comments are a draft and are not implemented yet.

```go
//golyze:ignore errcheck/unchecked-error best-effort cleanup, see #123
os.Remove(tmp)
```

- **Rule IDs required:** there is no form that suppresses every rule, and no wildcard. A malformed comment or an unknown rule ID is an error.
- **Scope:** the line the comment ends, or the next statement without the blocks inside it. `//golyze:ignore-file` before the `package` clause covers the file. There are no range comments and no expiry dates.
- **Checked by rules:** `golyze/suppression-reason` requires a reason, optionally in a set form such as an issue reference. `golyze/unused-suppression` reports suppressions that suppress nothing.
- **New ones need approval:** suppressions beyond the baseline and weaker configuration are diagnostics until a person approves them with `golyze approve`, which adds one file under `.golyze/approvals/` to the pull request.
- **Migration:** `//nolint`, `//lint:ignore`, and `#nosec` are rewritten to match the diagnostics they actually suppress.

See [Suppressions in the design doc](docs/design.md#suppressions) for the reasoning and the open questions.

## Baseline

> [!NOTE]
> The baseline is a draft and is not implemented yet.

The baseline records existing violations per declaration and rule, so that only new ones fail.

- **Pull requests never edit the record:** approvals are new files under `.golyze/approvals/`, so concurrent pull requests do not conflict. `golyze run` and `--fix` never write under `.golyze/`.
- **One command rewrites the record:** `golyze baseline compact`, run by a scheduled job or by hand, shrinks counts to what remains and folds in the approvals. It never grows a count.
- **Growth is explicit:** `golyze approve` for one suppression or configuration weakening, `golyze baseline record` for violations that a rule or an upgrade adds, and `golyze baseline move` for renamed declarations.

See [Baseline in the design doc](docs/design.md#baseline) for the reasoning and the open questions.

## Custom rules

> [!NOTE]
> Custom rules are a draft and are not implemented yet.

```yaml
# .golyze/rules/no-banned-call.yaml: the rule local/no-banned-call
options:
  functions: { type: "[]string", default: [time.Now] }
message: "Do not call {f}."
hint: Use clock.Now so tests can control time.
pattern: $f($*_)
where:
  f: { object: { in: $options.functions } }
```

- **Two kinds:** pattern rules in YAML need no build and run in the same pass as built-in rules. Go rules and third-party go/analysis analyzers live in a Go module under `.golyze/rules/` and run in a Go worker that golyze builds and caches.
- **Shared through `extends`:** rules belong to the `golyze.yaml` next to them. A config that extends it by path gets its rules too, so a monorepo keeps shared rules in one place.
- **Changes need approval:** changing what a `warn` or `error` rule detects needs `golyze approve`. A rule changes freely while it is `shadow`.
- **Runs repository code:** with Go rules, `golyze run` builds and runs code from the repository without asking. Pattern rules run no code.

See [Custom rules in the design doc](docs/design.md#custom-rules) for the reasoning and the open questions.

## Repository layout

| Path | Contents |
|---|---|
| `cmd/golyze`, `golyzemain`, `internal` | The Go prototype of the core: loading, type checking, the analysis driver, the cache, built-in and local rules |
| `bench` | The benchmark corpus and the harness that measures golyze, golangci-lint, and guff on it |
| `docs` | Design documents |

## Development

Tools come from the Nix dev shell, and tasks run through [just](https://github.com/casey/just).

```sh
nix develop --command just check   # format check, lint, test, and workflow lint (same as CI)
nix develop --command just format  # format Go sources
```

## License

[MIT](LICENSE)
