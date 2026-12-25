# revive (golyze copy)

A copy of the packages golyze uses from github.com/mgechev/revive
(MIT, see LICENSE), wired in with a `replace` in golyze's go.mod.

The version, and the files that differ from upstream, are in
[copies.yaml](../../upstream/copies.yaml).

Six changes. `lint.Config.Importer` gives `Package.TypeCheck` the packages that
the linted one imports. Without it, revive has `go list -export` compile them,
once more for each package that golyze lints. golyze sets one that returns the
packages it has already type-checked, so the rules see the same types.

`lint.Config.DisregardComments` reports what `//revive:disable` comments hide.
The linter reads each file itself, comments included, so golyze cannot hide the
comments from it by handing over changed syntax trees.

`lint.FailurePosition.File` is the file that a failure is in. The names in `Start`
and `End` follow `//line` directives, and several files can name the same one.

`unused-receiver` and `modifies-value-receiver` skip a method without a body.
Upstream panics on it, in a goroutine of its own, which ends the whole run.

`empty-lines` counts the line ends of a comment to find its last line. Upstream
asks `go/ast`, whose answer is too early in a file with CRLF line ends, and
reports an empty line after a comment where there is none.

`package-comments` looks for blank lines between the package comment and
`package` by the lines of the file. Upstream takes the lines that `//line`
directives give, and reports a detached comment where there is no blank line
when a directive stands between the two.
