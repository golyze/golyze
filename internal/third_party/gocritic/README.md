# gocritic

go-critic's embedded ruleguard checkers
(`github.com/go-critic/go-critic/checkers/embedded_rules.go` and
`runRuleguardEngine` from `ruleguard_checker.go`, MIT, see
LICENSE), copied so golyze registers them in place of upstream's
`InitEmbeddedRules`. go-critic's native checkers are used as they are.

The version, and the files that differ from upstream, are in
[copies.yaml](../../upstream/copies.yaml).

Upstream loads all rules into one engine to list the rule groups, then
loads each group into an engine of its own when its checker first runs.
Every engine has its own importer cache, so the engine of all rules and
each group whose rules name a `fmt` or `io` type type-checked the package
and its dependencies from GOROOT's source again, in every process: with all
groups enabled, 0.3 to 0.4s of wall time and 0.85s of CPU on cobra. The copy keeps
the engines and their rules and changes where the types come from:

| Change | Why the output stays the same |
|---|---|
| the groups are read from the precompiled rules, with the fields the engine of all rules gives them | registering the checkers needs only the groups' names and docs |
| the runner's state, several MB of matcher buffers, is reused from a pool of the group's engine, where upstream allocated one for every file | ruleguard documents the state as reusable and resets it for every run |
| every group's engine starts from one set of imported packages: `io` and `fmt` read from the export data golyze bundles for the run's toolchain (`SetStdExport`), or, without it, the packages that loading all rules imports from source, once | the rules use these packages only to look up interfaces whose methods use predeclared types, which match the same whichever way a package was read |

`go test ./internal/third_party/gocritic` runs go-critic's own test data
of every embedded checker, once with the source import and once in a
process given the export data, where it also fails if a group imports a
package from source that `stdPreload` does not name. Update the copy by
taking the upstream files again and reapplying the lines marked `golyze:`.
