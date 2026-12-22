# revive (golyze copy)

A copy of the packages golyze uses from github.com/mgechev/revive v1.17.1
(MIT, see LICENSE), wired in with a `replace` in golyze's go.mod.

Two changes. `lint.NewImporter` makes the importer `Package.TypeCheck` uses,
in place of a fresh `importer.Default()` per package. That importer finds
only standard library packages, through `go list -export`, at about 60ms per
import and package; golyze sets one that returns the standard library packages
it has already type-checked and fails for the rest, as `importer.Default()`
does, so the rules see the same type information.

`lint.Config.DisregardComments` reports what `//revive:disable` comments hide.
The linter reads each file itself, comments included, so golyze cannot hide the
comments from it by handing over changed syntax trees.
