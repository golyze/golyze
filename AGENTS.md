# AGENTS.md

This file provides guidance to coding agents when working with code in this repository.

## Project

golyze is a fast Go linter built for AI coding agents. It is at the prototype stage. [docs/design.md](docs/design.md) is the source of truth for goals, architecture, and open questions; read the relevant section before changing behavior, and update it when a decision changes the design.

The first prototype of the core is written in Go; whether the core stays in Go or moves to Rust is decided from its measurements (see "Open questions and risks" in the design doc). The repository holds:

- `cmd/golyze`, `golyzemain` and `internal/...`: the Go prototype of the core, in the Go module `github.com/wadackel/golyze` at the repository root. A run with the repository's Go rules builds golyze again with them through `golyzemain` (see `internal/worker`).
- `bench`: the benchmark corpus and the harness that measures golyze, golangci-lint, and guff on it (see [bench/README.md](bench/README.md)).

## Canonical workflow

All commands run inside the Nix dev shell. Use the `just` recipes, which are what CI runs.

- `nix develop --command just check`: format check, lint, test, and workflow lint. Run this before declaring work complete.
- `nix develop --command just format`: `gofmt`.
- `nix develop --command just lint`: `go vet`.
- `nix develop --command just test`: `go test`.

## Documentation

- `README.md` and the pages in `docs` describe the target product. What does not work yet is marked *(planned)*. A pull request that implements a feature removes its marks and updates the roadmap in `README.md`.
- `internal/doctest` loads the YAML examples and the complete Go files. An example of something planned starts with a comment that contains `(planned)`, which skips it.

## GitHub Actions

- Workflow files use the `.yaml` extension.
- `uses:` lines stay on version tags, and `.github/workflows/actions.lock` pins them to commits. After adding or changing a `uses:` line, run `gh actions-lock` and commit the updated lockfile. Same-repository actions use the `$/` prefix (`uses: $/.github/actions/...`).

## Commits and PRs

- Use Conventional Commits, with a scope when one fits: `feat(cache): ...`, `fix(worker): ...`, `docs(design): ...`, `build(nix): ...`, `ci: ...`.

## Language

All committed artifacts are written in English: code, comments, commit messages, PR titles and bodies, issues, and docs.
