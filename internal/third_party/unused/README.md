# unused

A copy of `honnef.co/go/tools/unused` from v0.8.2 (MIT, see LICENSE), with
one change: object paths come from one `objectpath.Encoder` per analysis
instead of `objectpath.For` per object. `objectpath.For` traverses the whole
package scope on each call, which made the check quadratic in the number of
exported objects (U1000 took 640ms on samber/lo).

The output is the same; `go run ./bench diff` checks it against
golangci-lint. Update it by copying the upstream files again and reapplying
the change marked `paths`.
