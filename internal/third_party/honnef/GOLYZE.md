# honnef.co/go/tools (golyze copy)

A copy of the packages golyze uses from honnef.co/go/tools (MIT, see
LICENSE and LICENSE-THIRD-PARTY), wired in with a `replace` in golyze's
go.mod. The test data stays upstream: `go test ./internal/third_party/staticcheck`
runs every check's test data from the upstream module in the module cache.

The version, and the files that differ from upstream, are in
[copies.yaml](../../upstream/copies.yaml).

Changes in `pattern/match.go` keep what the pattern matcher matches:

- The bindings map is made on the first binding, not for every node tried.
- A pattern node's fields are found in the AST node's type through a table
  built once per pair of types, in place of a lookup of each field by name
  and a comparison of the types' names for every node tried.
- `Symbol` tests the identifier or selector a call names without building an
  `Or` pattern for every node, and rejects an object whose name is not the
  last element of the names it accepts before building its qualified name.
- The patterns of calls and of binary expressions, the most common ones, are
  matched without reflection, and the operator before the operands.

`analysis/code/nodes.go` makes lists of the nodes of a package by type once, and
`code.Preorder` and `code.Matches` go over those that a check asks for, in the order of
the inspector. An inspector goes past every node of the package for each check, and about
60 checks do that. `code.Within` does the same inside a function. Identifiers have no
list: nearly half of the nodes are some, and few checks look at all of them.
`code.Matches` also leaves out a pattern with a function that the package imports but does
not use.

One package is added: `golyze/typeindex` exposes the type index analyzer the
checks share, so that golyze can build it again from fewer files for them
(driver.Options.Views), and to have it forward to the index of
golang.org/x/tools' copy of the package, which govet's checks build
(`Share`). The two copies differ only in a helper of `Calls` that x/tools
has since moved to the inspector, so the index in
`internal/xtools-internal/typesinternal/typeindex` gains a `shared` field
its methods forward to when set, and `Shared`, which makes such an index.

golyze builds the Go rules of a repository with this copy, whatever version
their `go.mod` requires. So its packages export all that those of upstream
export, with the same types, and `go test ./internal/upstream` compares them.
They may export more. The copy leaves out the packages that golyze does not use.

The checks take the facts on purity and deprecation from `purity.Lazy` and
`deprecated.Lazy`, whose results read a fact when a check asks for it
(`Pure`, `Object`, `Package`), instead of building maps of every fact of every
dependency for each package: only checks of root packages read them. The
`Analyzer` of upstream in the same package makes these maps from `Lazy`, for
the Go rules that use it. It has no `FactTypes` itself, since `analysis.Validate`
refuses a type of facts that two analyzers have.
`code.MayHaveSideEffectsFunc` serves the checks that use `purity.Lazy`.

A question about a function of another module makes golyze analyze that function
(`internal/driver/ondemand.go`), so the analyzers ask few of them.
`purity.Lazy` and the result of `nilness` read a fact when a check asks for it,
where upstream collects those of all dependencies. `nilness` finds out about a
callee only when a value that the caller returns depends on it, and about a function
that is not exported only when a check of its package asks. SA4023 asks twice: first
whether a result is never nil, for which a callee that returns a literal nil needs no
analysis, and in full only when it would report the comparison. SA5012 looks at
the length of the argument first. The findings are the same, except that `nilness`
knows about a generic function wherever the source declares it. Upstream does only
when that is before its caller.

`go/types/typeutil`'s `NewTypeSet` and `CoreType` answer for a type that is
neither an interface, a type parameter, a union nor invalid without
`typeparams.NormalTerms`, whose answer for such a type is the type alone.

`go/ir` gains `Package.SkipInit`, which leaves chosen package-level
initializers out of the package's init function; golyze sets it for those of
generated files. It also gains `Package.Declare`, for the objects that a function
refers to when it is built without the rest of its package.

`Package.Build` builds the functions of a package with 512 or more on several goroutines,
each with a builder of its own. Upstream lets the packages of a program be built at once,
so what builders share has locks already. The IR is the same (`TestBuildInParallel`).

SA1016 offers no fix that would leave `signal.Notify`, `Ignore` or `Reset`
without signals, since they then act on every signal, and offers `SIGTERM`
in place of `SIGKILL` only for `Notify`. Its findings are the same.
`internal/third_party/staticcheck/testdata/sa1016` has the expected fixes, which
replace those of the upstream test data.

The redundant type checks, QF1011 and ST1023, report nothing for a declaration
whose expression does not type-check on its own, such as `h[int]` when the
declared type gives the other type argument. Upstream panics there. Nor do
they for one whose expression is a generic function without type arguments,
such as `slices.Compare`, which upstream reports although the code does not
compile without the declared type.
`internal/third_party/staticcheck/testdata/redundanttype` holds the example.

SA5012 reports calls in `defer` and `go` statements, and calls such as `f(g())` where `g` gives
several arguments. Upstream panics there.
`internal/third_party/staticcheck/testdata/sa5012` holds the examples.

SA1019 also reports what is deprecated in a package of a module whose path has
no dot, such as `myapp/a`, which upstream takes for one of the standard library
that its list does not know. The package itself says that it belongs to a module, with
the fact `deprecated.InModule`.

SA4013 offers "Remove double negation" before "Turn into single negation",
which changes the value, since golyze applies the first fix. The removal
keeps the parentheses of the operand. Its findings are the same.

The edit of SA1006's fix reaches to the format, so that golyze does not apply the one of
govet's printf to the same call: each of them makes the other wrong.

Update the copy by taking the upstream packages again (the list is
`go list -deps -test ./...` filtered to the module) and reapplying these
changes.
