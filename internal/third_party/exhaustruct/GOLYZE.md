# exhaustruct v5 (golyze copy)

A copy of the packages golyze uses from dev.gaijin.team/go/exhaustruct/v5
v5.2.0 (MIT, see LICENSE), wired in with a `replace` in golyze's go.mod.
Tests, their data and the command are left out.

Two changes. `Config.DisregardIgnore` checks what an `//exhaustruct:ignore`
directive leaves out. The analyzer reads the directive on a type from the file
that declares it, in other packages too, so golyze cannot hide the directive by
handing over changed syntax trees, as it does for other linters. For the same
reason `Config.ReadFile` lets golyze lint files with other contents than those
on disk.
