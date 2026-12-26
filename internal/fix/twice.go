package fix

import (
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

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

// ParseImported parses the imports of src, and reads no further: every run
// looks at the files with a fix, which can be large.
func ParseImported(src []byte) *Imported {
	fset := token.NewFileSet()
	// What does not parse gives the imports before the error, and the type
	// check reports it.
	f, _ := parser.ParseFile(fset, "", src, parser.ImportsOnly)
	out := &Imported{src: src, counts: importCounts(f), end: len(src)}
	if f == nil || f.Name == nil {
		return out
	}
	after := f.Name.End()
	if n := len(f.Decls); n > 0 {
		after = f.Decls[n-1].End()
	}
	at := min(fset.PositionFor(after, false).Offset, len(src))
	var s scanner.Scanner
	rest := token.NewFileSet().AddFile("", -1, len(src)-at)
	s.Init(rest, src[at:], nil, 0)
	for {
		switch pos, tok, _ := s.Scan(); tok {
		case token.SEMICOLON:
		case token.EOF:
			return out
		default:
			out.end = at + rest.Offset(pos)
			return out
		}
	}
}

// CanImport reports whether edits can write an import, which takes a quote.
// Most fixes write none, and their files are not read for this.
func CanImport(s []report.Edit) bool {
	return slices.ContainsFunc(s, func(e report.Edit) bool { return strings.ContainsAny(e.Text, "\"`") })
}

// Second returns a path that the file imports a second time once it has the
// edits, which are sorted and do not overlap, or "". As for
// staticcheck/ST1019, a blank import does not count.
func (x *Imported) Second(fix []report.Edit) string {
	fix = x.head(fix)
	if !CanImport(fix) || fix[len(fix)-1].End > len(x.src) {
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
