# Contributing

Bug reports and issues are welcome, and so are reports of a difference from golangci-lint.

The design still changes often. Before a large pull request, open an issue so that we can agree on the direction first. Small fixes can go straight to a pull request.

## Set up

Tools come from a [Nix](https://nixos.org) dev shell, and tasks run through [just](https://github.com/casey/just):

```sh
nix develop --command just check    # format check, lint, tests and workflow lint, as in CI
nix develop --command just format   # format Go sources
nix develop --command just test     # tests only
```

To try a change on another module, install your build with `go install ./cmd/golyze`.

## Repository layout

| Path | Contents |
|---|---|
| `cmd/golyze`, `golyzemain`, `internal` | golyze itself: loading, type checking, the analysis driver, the cache, built-in and custom rules |
| `bench` | The benchmark corpus and the harness that measures golyze, golangci-lint and guff on it ([README](bench/README.md)) |
| `docs` | Documentation ([contents](docs/README.md)) |

Read the relevant section of the [design doc](docs/design.md) before you change behavior, and update it when a decision changes.

## Documentation

The README and the pages in `docs` describe the golyze we are building toward, and mark what does not work yet as *(planned)*. A pull request that implements a feature also removes its *(planned)* marks and updates the roadmap in the README.

A test loads the YAML examples and the complete Go files in the README and `docs`, so a rule ID or option that does not exist fails it. An example of something planned starts with a comment that contains `(planned)`, and the test skips it.

## Pull requests

- Commit messages and titles follow [Conventional Commits](https://www.conventionalcommits.org), with a scope when one fits: `fix(worker): ...`.
- Code, comments, commit messages and documentation are in English.
- A pull request that makes golyze slower fails the Bench check. When the cost is worth it, a maintainer adds the `bench-accept` label.
