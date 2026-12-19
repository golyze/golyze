# revive (golt copy)

A copy of the packages golt uses from github.com/mgechev/revive v1.17.1
(MIT, see LICENSE), wired in with a `replace` in golt's go.mod.

One change: `lint.NewImporter` makes the importer `Package.TypeCheck` uses,
in place of a fresh `importer.Default()` per package. That importer finds
only standard library packages, through `go list -export`, at about 60ms per
import and package; golt sets one that returns the standard library packages
it has already type-checked and fails for the rest, as `importer.Default()`
does, so the rules see the same type information.
