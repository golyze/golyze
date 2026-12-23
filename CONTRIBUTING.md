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

`docs/third-party-licenses.md` is generated too, from the dependencies golyze links and the copies in `internal/third_party`. Its test also fails when the license of one of them is not known to allow distribution with GPL-3.0-only code, and says what to do. After you add or remove a dependency, write it again:

```sh
go test ./internal/doctest -run TestThirdPartyLicenses -update
```

A test loads the YAML examples and the complete Go files in the README and `docs`, so a rule ID or option that does not exist fails it. An example of something planned starts with a comment that contains `(planned)`, and the test skips it.

## Linters and copied code

golyze runs linters from other projects, and holds copies of some of their code in `internal/third_party`. Two files record where each comes from, so that a change upstream can be noticed:

- [`internal/upstream/linters.yaml`](internal/upstream/linters.yaml): the modules of each linter, and what golyze takes from golangci-lint
- [`internal/upstream/copies.yaml`](internal/upstream/copies.yaml): the upstream module, version and files of each copy

The comments at the top of each file explain its fields. This test compares both files with the code and with the upstream files, which it downloads. Its messages name what is missing and where to add it:

```sh
go test ./internal/upstream
```

### Add or remove a linter

Add its record to `linters.yaml` or remove it. List a module under `modules` of the linter when golyze takes rules or options from it, and under `libraries` when the linter only uses it. Record under `golangci-lint` of the linter when golyze has its own version of code in golangci-lint, or follows a value that golangci-lint sets in place of the linter's default. The test cannot find every missing entry there, so compare golangci-lint's `pkg/golinters/<linter>`, the helpers it calls, and the defaults in `pkg/config/linters_settings.go`. A helper that several linters use goes under `files` of `golangci-lint` at the top of the file.

### Record a copy

1. Put the files in a directory of their own in `internal/third_party`, with the upstream license. Copy whole packages at their upstream paths, and wire them in with a `replace` in `go.mod`, or copy only the files you need.
2. Add the directory to `copies.yaml`, with the upstream `module` and the `version` you copied.
3. Under `files`, list each file that you changed, with the change in a sentence. List a file that has another path upstream or holds parts of upstream files with the paths in `from`.
4. Under `own`, list the files that are not from upstream, such as tests you wrote.
5. Leave out files that are identical to the upstream file at the same path. The test takes every file that is not listed for one, and fails when it differs.
6. Say in a `GOLYZE.md` or `README.md` in the directory why the copy exists, and why its output stays the same.

Text or code that you take from the module into a file outside `internal/third_party` goes under `outside`, by the file's path from the root. Nothing finds such a file for you, so record it when you add it.

To update a copy, take the upstream files again, reapply the changes, and set the new `version`, in `go.mod` too when it replaces the module. A new version in `go.mod` alone fails the test, because the copy would stay as it is.

When a later upstream version changes nothing that matters for a copy, keep the copy and record the version you looked at:

```yaml
    reviewed:
      version: v1.3.0
      reason: Only the command changed, which the copy leaves out.
```

## Pull requests

- By opening a pull request, you provide your contribution under [GPL-3.0-only](LICENSE), the license of golyze.
- Commit messages and titles follow [Conventional Commits](https://www.conventionalcommits.org), with a scope when one fits: `fix(worker): ...`.
- Code, comments, commit messages and documentation are in English.
- A pull request that makes golyze slower fails the Bench check. When the cost is worth it, a maintainer adds the `bench-accept` label, which re-runs the failed jobs. A new push removes the label.
- The `automerge-gate/all-passed` check waits for every other check on the pull request and passes only if none of them failed. It runs again by itself after a re-run of Bench. After a re-run of any other check, re-run it too.
