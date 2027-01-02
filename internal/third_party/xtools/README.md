# xtools

Copies of five `golang.org/x/tools` analyzers (BSD-3-Clause, see
LICENSE): `go/analysis/passes/directive`, `go/analysis/passes/buildtag`,
`go/analysis/passes/stdversion`, `go/analysis/passes/printf` and
`go/analysis/passes/nilness`. directive and buildtag have two changes
each. The Go files the build ignores come from the `ignoredfiles` analyzer,
which parses them once and in parallel, instead of each analyzer parsing
every one of them again in turn. On `golang.org/x/sys/unix`, with hundreds
of files for other platforms, the two analyzers were most of the run
(dev-cold on x/sys: 187ms before, 138ms after).

The version, and the files that differ from upstream, are in
[copies.yaml](../../upstream/copies.yaml).

The diagnostics are the same: directive still skips a file that does not
parse, and buildtag still stops at the first one. The documentation and URL
come from the upstream analyzers.

Both also read a file that is not Go source only as far as they look into
it: the `header` package reads up to the line where their loops stop
(`headerEnd` in each, which follows those loops), instead of reading the
whole file and computing all its lines. go-sqlite3's package holds a
9.8MB C file of which they read the license comment (33ms each before).
`TestHeaderEnd` checks that the start gets the diagnostics the whole file
gets, on examples and, with `GOLYZE_HEADER_CORPUS`, on every C, C++,
assembly, Objective-C, Fortran and SWIG file of a directory tree.

`stdversion` is a copy of `go/analysis/passes/stdversion` that keeps the
answers of `TooNewStdSymbols` (in `toonew.go`, from
`internal/typesinternal`) for the standard library's packages for the whole
run (`memo.go`), where upstream computes them again in every package's
pass: 5.6% of the CPU time on golang.org/x/tools. `internal/stdlib` and
`internal/versions` are upstream's internal packages it needs, unchanged
but for `PackageSymbols`, which is built on first use: golyze also links
upstream's copy, and building a second one at start-up made warm runs,
which analyze nothing in 16ms, 6 to 9% slower in CPU time on the runners.
`TestUpstream` runs upstream's test data through it.

`printf` finds the implementations of the package's interface methods
(`methodImplementations`, a `satisfy.Finder` walk over every expression)
only when an interface method is a wrapper candidate, the one case that
reads them: 2.3% of the CPU time in the Linux runners' profile, for
packages that almost never have such a method. It goes through them as the source has them: the last one
that is a wrapper decides the kind of the interface method, and the order of a map, as
upstream has it, made findings come and go between runs. When golyze analyzes a function
of another module for its fact (`importuse.Apart`), it checks no calls there. It asks
for the fact of a called function only when the last parameter is an `...any`, as only
those have one. Its fact type keeps the
name `*printf.isWrapper`, under which gob reads the standard library's
embedded facts. `TestUpstream` runs upstream's test data through it, and
fails when the walk never runs.

`nilness` differs in one function: `slice2ArrayPtrLen` goes by the type set
of the conversion's result and of what it points to, where upstream v0.54.0
asserts an unnamed pointer to an array and panics on `P(s)` with
`type P *[4]byte`, and on a conversion to a type parameter. Its
documentation comes from the upstream analyzer. `TestUpstream` runs
upstream's test data through it. Once a release of golang.org/x/tools has the
fix, drop the copy: update `go.mod`, import the upstream analyzer in
`internal/linters/standard.go` again, and remove `nilness`,
`internal/astutil/comment.go`, `internal/moreiters` and their records in
copies.yaml.

`stdsymbols` is golyze's own code: it asks `internal/stdlib` which package
exports some names, for the imports that `golyze run --fix` adds.

The other packages under `internal` hold upstream's internal code these
copies need: whole files where a package is copied as is, and in
`astutil`, `typesinternal` and `typeparams/common.go` only the functions
they call.

Update by copying the upstream files again and reapplying the changes around
`ignoredfiles` and `header`, stdversion's memo, printf's guard and
nilness's function.
