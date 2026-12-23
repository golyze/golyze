# unused

A copy of `honnef.co/go/tools/unused` (MIT, see LICENSE), with
one change: object paths come from one `objectpath.Encoder` per analysis
instead of `objectpath.For` per object. `objectpath.For` traverses the whole
package scope on each call, which made the check quadratic in the number of
exported objects (U1000 took 640ms on samber/lo).

The version, and the files that differ from upstream, are in
[copies.yaml](../../upstream/copies.yaml).

A node keeps its `types.Object`, converted to an `Object` (name, kind,
object path, positions) only when reported: converting every node made
golyze 4.6% slower on opentelemetry-go. `Result.Used` therefore holds only the used
objects that share a name with an unused one, which is all golyze's wrapper
looks up, and `Result.Quiet` is empty. `SerializedGraph.Merge`, for
whole-program mode, is left out. These changes are marked `golyze`.

The output is the same; `go run ./bench diff` checks it against
golangci-lint. Update it by copying the upstream files again and reapplying
the change marked `paths`.
