# Configuration

golyze reads the nearest `golyze.yaml` at or above the directory it runs in. Without one, it runs golangci-lint's default linters: errcheck, govet, ineffassign, staticcheck and unused.

```yaml
extends:
  - golyze:recommended

rules:
  staticcheck/ST1003: warn
  gocyclo/high-complexity: { level: warn, options: { min-complexity: 15 } }
  local/clock: error

overrides:
  - files: ["**/*_test.go"]
    rules:
      errcheck/unchecked-error: off

ignores:
  - "internal/gen/**"

builds:
  default: { tags: [integration] }
```

Unknown keys, rule IDs and options are errors, and golyze suggests the nearest rule ID, so a typo does not leave a rule off without notice. An unknown rule ID is an error at every level, `off` included, under `rules`, under `overrides` and in extended files.

There is one exception. golyze learns the names of [Go rules](custom-rules.md#analyzers) by building them, and does not build them only to check a name. When a Go rule module is visible and no Go rule is enabled, an unknown `local/` ID set to `off` passes.

## Rules

A rule ID has the form `linter/check`: `govet/printf`, `staticcheck/SA4006`. `golyze rules` lists all of them. Rules under `local/` are [your own](custom-rules.md).

A linter's older golangci-lint names, `vet`, `vetshadow`, `gosimple` and `stylecheck`, are unknown in rule IDs and presets. They work in `//nolint` comments and in the `.golangci.yml` that `golyze migrate golangci-lint` reads, which writes `govet/...` and `staticcheck/...` for them.

The value is a level, or a level with options:

| Level | Effect |
|---|---|
| `error` | Reported, and the run fails |
| `warn` | Reported |
| `shadow` | Recorded in the `json` output only, to try a rule out |
| `off` | Does not run |

Options have the names of golangci-lint's settings.

## Presets

| Preset | Rules |
|---|---|
| `golyze:recommended` | golangci-lint's default linters |
| `golyze:<linter>` | The checks that a linter enables by default |
| `golyze:<linter>/all` | Every check of a linter |

Every rule in a preset is an `error`.

## Order

`extends` applies from top to bottom, then `rules`, then the matching `overrides`. A later value replaces an earlier one entirely, options included.

`extends` takes presets and other `golyze.yaml` files by relative path:

```yaml
extends:
  - golyze:recommended
  - ../../golyze.yaml
```

Shared configurations from a Go module, by path and version, are *(planned)*:

```yaml
# (planned)
extends:
  - github.com/acme/go-lint-config@v1.4.0
```

## Files

- **`overrides`** changes the level of rules in the files its globs match. Options in `overrides` have no effect yet *(planned)*.
- **`ignores`** drops the issues in the files its globs match. They are still type-checked.
- **Globs** support `*`, `**` and `?`, and are relative to the directory of the `golyze.yaml`. A glob that starts with `!` takes files out again.
- **Generated files** with the `// Code generated ... DO NOT EDIT.` header are skipped.
- **`builds`** sets the build tags. One build works today. Several, merged into one report, are *(planned)*.

In a repository with several `golyze.yaml` files, one run uses one of them. Applying the nearest one to each file is *(planned)* ([#107](https://github.com/golyze/golyze/issues/107)).

## Suppressions

golyze honors golangci-lint's `//nolint` comments with the same rules:

```go
os.Remove(tmp) //nolint:errcheck // best-effort cleanup
```

golyze's own comment names the exact rule and gives the reason *(planned)*:

```go
//golyze:ignore errcheck/unchecked-error best-effort cleanup, see #123 (planned)
os.Remove(tmp)
```

- **Rule IDs are required.** No form suppresses every rule.
- **Scope:** the line it ends, or the next statement without the blocks inside it. `//golyze:ignore-file` before the `package` clause covers the file.
- **Checked by rules:** `golyze/suppression-reason` requires a reason, and `golyze/unused-suppression` reports comments that suppress nothing. Both are off by default.

See [Suppressions in the design doc](design.md#suppressions).

## Moving from golangci-lint

```sh
golyze migrate golangci-lint
```

This reads `.golangci.yml` (version 2) and writes `golyze.yaml`, replacing an existing one. `.golangci.yml` stays as it is, so you can run both while you compare. `-config` and `-o` choose other files.

- **Converted:** the enabled linters and their settings, and build tags.
- **Not converted yet** *(planned)*: exclusions, both presets and rules. Expect issues that golangci-lint hid. golyze prints one `not converted` line for each setting it left out, and an `overrides` or `ignores` entry often replaces it.
- **Out of scope:** formatters.

## Old violations *(planned)*

- **While you work:** [`golyze run --changed`](cli.md#only-what-a-change-added-planned) reports only what a change added, and needs no file in the repository.
- **Baseline** ([#85](https://github.com/golyze/golyze/issues/85)): after that, golyze will also keep a committed record of old violations per declaration and rule, so that a full run fails only on new ones. New suppressions and weaker configuration will need `golyze approve`.

See [Baseline in the design doc](design.md#baseline).
