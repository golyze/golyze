package check

import (
	"cmp"
	"go/types"
	"maps"
	"slices"
	"strings"
)

// TypeErrorPassedOn returns what u passes to its importers when it, or a package
// that it imports, directly or not, has a type error and no target says so. Unlike
// with a syntax error, the importers are analyzed.
func (u *Unit) TypeErrorPassedOn() string {
	// A target reports its errors, and those of other packages at its imports.
	if u.Pkg.Target || u.Pkg.Reported || u.Pkg.Standard {
		return ""
	}
	// go build stops at the package that the others need.
	if len(u.wrong) > 0 {
		return u.wrong[slices.Min(slices.Collect(maps.Keys(u.wrong)))]
	}
	// Uses of what cgo failed on are reported where they are, and a syntax error is
	// passed on by itself.
	if u.DepErrors || u.DepCgoErrors || len(u.ParseErrors)+len(u.Pkg.Built().CgoErrors) > 0 {
		return ""
	}
	// go builds a file for a newer Go than golyze's.
	errs := slices.DeleteFunc(slices.Clone(u.TypeErrors), func(e types.Error) bool {
		return ForNewerGo(e) || continues(e)
	})
	if len(errs) == 0 {
		return ""
	}
	// As go build names it, also in what cgo makes of a file.
	first := slices.MinFunc(errs, func(a, b types.Error) int {
		p, q := a.Fset.PositionFor(a.Pos, true), b.Fset.PositionFor(b.Pos, true)
		return cmp.Or(strings.Compare(p.Filename, q.Filename), cmp.Compare(p.Line, q.Line), cmp.Compare(p.Column, q.Column))
	})
	return "type error in " + u.Pkg.PkgPath + ": " + shortError(first.Fset.PositionFor(first.Pos, true), first.Msg)
}

// ImportsTypeError reports whether an import of u leads to a type error that no
// target reports.
func (u *Unit) ImportsTypeError() bool { return len(u.wrong) > 0 }
