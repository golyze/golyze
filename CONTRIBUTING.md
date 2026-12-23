# Contributing

Bug reports and issues are welcome, and so are reports of a difference from golangci-lint.

The design still changes often. Before a large pull request, open an issue so that we can agree on the direction first. Small fixes can go straight to a pull request.

## Set up

[Go](https://go.dev/doc/install) 1.27 or later and a C compiler are enough to change Go code. `go.mod` names the Go release that CI uses, and an older `go` command downloads it by itself:

```sh
go test ./...
go vet ./...
go run ./cmd/golyze run ./...                  # golyze lints itself with golyze.yaml
(cd hint && go vet ./... && go test ./...)     # a Go module of its own
gofmt -l cmd bench hint internal golyzemain    # lists files that need formatting
```

Tasks run through [just](https://github.com/casey/just), and CI runs the same recipes. A [Nix](https://nixos.org) dev shell provides just and every other tool the repository uses:

```sh
nix develop --command just check    # format check, lint, tests and workflow lint
nix develop --command just format   # format Go sources
nix develop --command just test     # tests only
```

Without Nix, install just yourself, and [actionlint](https://github.com/rhysd/actionlint) and [zizmor](https://github.com/zizmorcore/zizmor) if you change a workflow.

To try a change on another module, install your build with `go install ./cmd/golyze`.

## Repository layout

| Path | Contents |
|---|---|
| `cmd/golyze`, `golyzemain`, `internal` | golyze itself: loading, type checking, the analysis driver, the cache, built-in and custom rules |
| `hint` | The Go package that Go rules use to attach a hint, a Go module of its own |
| `bench` | The benchmark corpus and the harness that measures golyze, golangci-lint and guff on it ([README](bench/README.md)) |
| `docs` | Documentation ([contents](docs/README.md)) |

Read the relevant section of the [design doc](docs/design.md) before you change behavior, and update it when a decision changes.

## Documentation

The README and the pages in `docs` describe the golyze we are building toward, and mark what does not work yet as *(planned)*. A pull request that implements a feature also removes its *(planned)* marks and its row in the roadmap of the README, which lists only what is not done.

`docs/rules.md` is generated from the rules in the code, and a test fails when the two differ. After you add or change a built-in rule, or update a linter, write it again:

```sh
go test ./internal/doctest -run TestRulesPage -update
```

A test loads the YAML examples and the complete Go files in the README and `docs`, so a rule ID or option that does not exist fails it. An example of something planned starts with a comment that contains `(planned)`, and the test skips it.

## Pull requests

- Commit messages and titles follow [Conventional Commits](https://www.conventionalcommits.org), with a scope when one fits: `fix(worker): ...`.
- Code, comments, commit messages and documentation are in English.
- A pull request that makes golyze slower fails the Bench check. When the cost is worth it, a maintainer adds the `bench-accept` label and re-runs the failed jobs.
- The `automerge-gate/all-passed` check waits for every other check on the pull request and passes only if none of them failed. It runs again by itself after a re-run of Bench. After a re-run of any other check, re-run it too.
