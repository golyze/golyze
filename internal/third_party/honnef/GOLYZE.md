# honnef.co/go/tools (golyze copy)

A copy of the packages golyze uses from honnef.co/go/tools v0.8.2 (MIT, see
LICENSE and LICENSE-THIRD-PARTY), wired in with a `replace` in golyze's
go.mod. The test data stays upstream: `go test ./internal/third_party/staticcheck`
runs every check's test data from the upstream module in the module cache.

Update the copy by taking the upstream packages again (the list is
`go list -deps -test ./...` filtered to the module) and reapplying these
changes.
