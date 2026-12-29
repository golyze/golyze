# AGENTS.md

This file provides guidance to coding agents when working with code in this repository.

## Project

golyze is a Go linter for AI coding agents. A repository adopts analyzers while old violations remain, then moves them into `go test` through Go's experimental `go.vet` files (golang/go#82464). An agent sees only what a change adds, and golyze keeps covering what those files leave out. It is at the prototype stage. [docs/design.md](docs/design.md) is the source of truth for goals, architecture, and open questions; read the relevant section before changing behavior or proposing to add, drop, postpone or redesign something, and quote what it already decided in the proposal. Update it when a decision changes the design.

The core is written in Go (see "Alternatives considered" in the design doc for why not Rust). The repository holds:

- `cmd/golyze`, `golyzemain` and `internal/...`: the core, in the Go module `github.com/golyze/golyze` at the repository root. A run with the repository's Go rules builds golyze again with them through `golyzemain` (see `internal/worker`).
- `bench`: the benchmark corpus and the harness that measures golyze on it and compares it with go vet and staticcheck (see [bench/README.md](bench/README.md)).
- `site`: the configuration of the documentation site, built from `docs` and sections of `README.md` with VitePress.
- `release`: the scripts that build a release and check its installation, and the test of which files call for one (see "Releases" in [CONTRIBUTING.md](CONTRIBUTING.md)).

To see what each package of `internal` holds, run `go list -f '{{.ImportPath}}: {{.Doc}}' ./internal/... | grep -v third_party`. golyze does not link `internal/upstream` and `internal/scheduled`, which serve the checks of upstream projects, `internal/crashcheck`, which `just crash-check` runs, `internal/benchpage`, which writes `docs/benchmarks.md`, nor the test packages `internal/cachetest`, `internal/doctest`, `internal/lettercase/lettercasetest`, `internal/renovatetest`, `internal/schematest` and `internal/uncached`.

## Canonical workflow

Run commands inside the Nix dev shell. Use the `just` recipes, which CI runs too, with the Go release that the `toolchain` line in `go.mod` names instead of the dev shell.

- `nix develop --command just check`: format check, lint, test, and workflow lint. Run this before declaring work complete.
- `nix develop --command just format`: `gofmt`.
- `nix develop --command just lint`: `go vet`, and golyze built from the source, with [.golyze.yaml](.golyze.yaml) and the rules of this repository in `.golyze/rules`.
- `nix develop --command just test`: `go test`, in three parts. CI runs each in a job of its own, and spreads `internal/cli` over two.

## Documentation

- `README.md` and the pages in `docs` describe the target product. What does not work yet is marked *(planned)*. A pull request that implements a feature removes its marks and its row in the roadmap of `README.md`, which lists only what is not done.
- `docs/rules.md` is generated. After a change of a built-in rule, `go test ./internal/doctest -run TestRulesPage -update` writes it.
- `docs/benchmarks.md` is generated from the times and the template in `internal/benchpage`. After a change of either, `go test ./internal/doctest -run TestBenchmarksPage -update` writes it. How to measure again is in [bench/README.md](bench/README.md#update-the-benchmarks-page).
- `internal/skill/*.md` is what `golyze skill get` prints for agents that use golyze. A pull request that changes a command, or what an agent should do with a finding, updates it.
- Of the lint and the tests, CI runs only `just conflict-markers` and `just test-docs` on a pull request that changes nothing but documentation (see the job `changes` in `.github/workflows/pull-request.yaml`). A test that reads the documentation therefore belongs in `internal/doctest`. The exception is the Neovim test of `docs/editors.md`, which the job `neovim` runs on every pull request.
- `site` builds the documentation site from the pages of `docs` for users (see [CONTRIBUTING.md](CONTRIBUTING.md#the-documentation-site)). Keep `docs/*.md` free of front matter, HTML and the syntax of VitePress. After a change of a heading or a link there, `nix develop --command just site-check` finds broken links and anchors.
- `internal/doctest` loads the YAML examples and the complete Go files. An example of something planned starts with a comment that contains `(planned)`, which skips it.

## Linters and copied code

- Every linter has a record in `internal/upstream/linters.yaml`, and every directory of `internal/third_party` one in `internal/upstream/copies.yaml`. Every option, flag or rule of a linter that golyze does not offer has one in `internal/upstream/options.yaml`. After adding, changing or removing any of them, update the record as [CONTRIBUTING.md](CONTRIBUTING.md#linters-and-copied-code) says; `go test ./internal/upstream` names what is missing.

## File names

- YAML files use the `.yaml` extension, and `just lint` fails on `.yml`. Third-party code in `internal/third_party` keeps its names, `.github/ISSUE_TEMPLATE/config.yml` has the only name that GitHub reads, and text about a user's golangci-lint configuration still says `.golangci.yml`.

## GitHub Actions

- `uses:` lines stay on version tags, and `.github/workflows/actions.lock` pins them to commits. After adding or changing a `uses:` line, run `gh actions-lock` and commit the updated lockfile. Same-repository actions use the `$/` prefix (`uses: $/.github/actions/...`).

## Issues

- Every issue has a type: `Bug` (golyze behaves differently from what it documents, or crashes, hangs or uses resources without limit), `Feature` (a user would see new or better behavior) or `Task` (users do not see the result). Set it with `gh issue create --type`.
- The forms in `.github/ISSUE_TEMPLATE` are for people who report from outside. In this repository, write a bug with the headings of the bug form, and a feature or task with `Behavior`, `Done when` and `Out of scope`.
- An issue that has to wait for another one says so with `--blocked-by <number>`, not only in the text.
- Labels are for exceptions, and most issues have none. Read their descriptions with `gh label list` and add one only when its description is met. They are declared in golyze/infra, and a label created on GitHub is deleted.
- An issue can be started when no open issue blocks it and it does not carry `needs-decision`: `gh issue list --search "-is:blocked -label:needs-decision"`.
- Do not add `bench-accept`: accepting a slowdown is a maintainer's decision.

## Commits and PRs

- Use Conventional Commits, with a scope when one fits: `feat(cache): ...`, `fix(worker): ...`, `docs(design): ...`, `build(nix): ...`, `ci: ...`.
- The title of a PR becomes the commit on `main` and decides the next version, and CI checks its form. Mark a breaking change with `!`. Do not change `VERSION`; the release pull request does.

## Language

All committed artifacts are written in English: code, comments, commit messages, PR titles and bodies, issues, and docs.
