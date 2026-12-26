package fix

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"sort"
	"strconv"

	"github.com/golyze/golyze/internal/report"
)

// Imported is what a file imports, to tell the fixes after which it would
// import a package twice.
type Imported struct {
	src    []byte
	counts map[string]int
	// end is where the declarations after the imports start. An edit behind it
	// cannot add an import, and a file can have thousands of such fixes.
	end int
}

// ParseImported parses the imports of src.
func ParseImported(src []byte) *Imported {
	fset := token.NewFileSet()
	// What does not parse gives the declarations before the error, and the
	// type check reports it.
	f, _ := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	out := &Imported{src: src, counts: importCounts(f), end: len(src)}
	if f == nil {
		return out
	}
	for _, d := range f.Decls {
		if gd, ok := d.(*ast.GenDecl); !ok || gd.Tok != token.IMPORT {
			out.end = fset.PositionFor(d.Pos(), false).Offset
			break
		}
	}
	return out
}

// Second returns a path that the file imports a second time once it has the
// edits, which are sorted and do not overlap, or "". As for
// staticcheck/ST1019, a blank import does not count.
func (x *Imported) Second(fix []report.Edit) string {
	fix = x.head(fix)
	if len(fix) == 0 || fix[len(fix)-1].End > len(x.src) {
		return ""
	}
	// What follows is not copied for each of thousands of fixes.
	src := x.src[:max(x.end, fix[len(fix)-1].End)]
	f, _ := parser.ParseFile(token.NewFileSet(), "", edits(fix).apply(src), parser.ImportsOnly)
	after := importCounts(f)
	for _, path := range slices.Sorted(maps.Keys(after)) {
		if after[path] > max(x.counts[path], 1) {
			return path
		}
	}
	return ""
}

// head returns the edits, of those sorted by where they start, that can add an
// import.
func (x *Imported) head(s []report.Edit) []report.Edit {
	return s[:sort.Search(len(s), func(i int) bool { return s[i].Start > x.end })]
}

// twice reports whether a file imports a package twice once it has the edits of
// a fix beside those taken before. Two fixes can each add one of the two.
func twice(files map[string]*Imported, taken map[string]edits, fix []report.Edit) bool {
	both, add := map[string]edits{}, []report.Edit(nil)
	for _, e := range fix {
		if x := files[e.File]; e.Start <= x.end {
			both[e.File], add = slices.Clone(x.head(taken[e.File])), append(add, e)
		}
	}
	// What meets a taken edit is not taken anyway.
	if !take(both, add) {
		return false
	}
	for name, s := range both {
		if files[name].Second(s) != "" {
			return true
		}
	}
	return false
}

// importCounts counts the imports of each path, without the blank ones.
func importCounts(f *ast.File) map[string]int {
	out := map[string]int{}
	if f != nil {
		for _, i := range f.Imports {
			if givesName(i) {
				path, _ := strconv.Unquote(i.Path.Value)
				out[path]++
			}
		}
	}
	return out
}

// givesName reports whether an import gives code a name for its package.
func givesName(i *ast.ImportSpec) bool { return i.Name == nil || i.Name.Name != "_" }
