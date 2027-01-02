package fix

import (
	"bytes"
	"cmp"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/suppress"
	"github.com/golyze/golyze/internal/third_party/xtools/stdsymbols"
)

// TypeError is what the type checker says about an offset in a file.
type TypeError struct {
	Offset  int
	Message string
}

// Imports removes the imports that a file does not use and adds those of the
// standard library that it lacks and does not import under another name, both as the type checker found them. It
// leaves alone what has more than one answer, and returns the text as it is
// when there is nothing to do. lost are the comments that it deletes along with
// the imports.
//
// Only the import lines change, so that a file that gofmt would change is not
// formatted, as goimports would do.
func Imports(src []byte, errs []TypeError) (text []byte, lost []string) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return src, nil
	}
	file := fset.File(f.FileStart)
	unused := map[*ast.ImportSpec]bool{}
	undefined := map[string]map[int]bool{} // name → where
	for _, e := range errs {
		if strings.Contains(e.Message, " imported and not used") || strings.Contains(e.Message, " imported as ") && strings.HasSuffix(e.Message, " and not used") {
			for _, i := range f.Imports {
				if file.Offset(i.Pos()) <= e.Offset && e.Offset < file.Offset(i.End()) {
					unused[i] = true
				}
			}
		}
		if name, ok := strings.CutPrefix(e.Message, "undefined: "); ok && token.IsIdentifier(name) {
			if undefined[name] == nil {
				undefined[name] = map[int]bool{}
			}
			undefined[name][e.Offset] = true
		}
	}
	var es edits
	for _, d := range f.Decls {
		if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == token.IMPORT {
			es = append(es, without(src, gd, f.Comments, unused, file)...)
		}
	}
	es = append(es, importing(src, f, lacking(f, missing(f, undefined, file), unused), unused, file)...)
	if len(es) == 0 {
		return src, nil
	}
	slices.SortStableFunc(es, func(a, b report.Edit) int { return cmp.Or(a.Start-b.Start, a.End-b.End) })
	for i, e := range es[1:] {
		if e.Start < es[i].End {
			return src, nil
		}
	}
	if !ParseText(src).coversSame(es) {
		return src, nil
	}
	ends := newLines(src)
	for i, e := range es {
		es[i].Text = withEnds(e.Text, ends.eol(e.Start))
	}
	return Formatted(src, es.apply(src)), (&source{src: src}).lost(es)
}

// without returns the edits that remove the unused imports of a declaration.
func without(src []byte, d *ast.GenDecl, comments []*ast.CommentGroup, unused map[*ast.ImportSpec]bool, file *token.File) []report.Edit {
	remove := []ast.Node{d}
	if !allIn(d, unused) {
		remove = nil
		for _, s := range d.Specs {
			if unused[s.(*ast.ImportSpec)] {
				remove = append(remove, s)
			}
		}
	}
	var out []report.Edit
	for _, n := range remove {
		end := file.Offset(n.End())
		s, ok := n.(*ast.ImportSpec)
		if !ok && !d.Lparen.IsValid() {
			s = d.Specs[0].(*ast.ImportSpec)
		}
		if s != nil && s.Comment != nil {
			end = file.Offset(suppress.GroupEnd(file, s.Comment))
		}
		doc := d.Doc
		if ok {
			doc = s.Doc
		}
		start := startOf(src, n.Pos(), doc, comments, file)
		if doc != nil && start > file.Offset(doc.Pos()) {
			for _, c := range doc.List {
				if strings.HasPrefix(c.Text, "//golyze:ignore") {
					from, to := lineOf(src, file.Offset(c.Pos()), file.Offset(suppress.CommentEnd(file, c)))
					out = append(out, report.Edit{Start: from, End: to})
				}
			}
		}
		from, to := lineOf(src, start, end)
		if len(bytes.TrimSpace(src[from:start]))+len(bytes.TrimSpace(src[end:to])) > 0 {
			continue // something else is on the line
		}
		// gofmt keeps a blank line at the start of a group.
		if ok && bytes.HasSuffix(bytes.TrimRight(src[:from], " \t\r\n"), []byte("(")) {
			if _, next := lineOf(src, to, to); len(bytes.TrimSpace(src[to:next])) == 0 {
				to = next
			}
		}
		out = append(out, report.Edit{Start: from, End: to})
	}
	return out
}

// startOf returns where to remove an import from, with the comments that are
// about it. go/ast has those in front of it on its line, such as
// /* a reason */ "sort", for no part of it.
func startOf(src []byte, pos token.Pos, doc *ast.CommentGroup, comments []*ast.CommentGroup, file *token.File) int {
	at := file.Offset(withDoc(pos, doc))
	for _, g := range slices.Backward(comments) {
		for i, c := range slices.Backward(g.List) {
			end := file.Offset(suppress.CommentEnd(file, c))
			if end > at || bytes.IndexByte(src[end:at], '\n') >= 0 || !blank(src[end:at]) {
				continue
			}
			if at = file.Offset(c.Pos()); i == len(g.List)-1 {
				at = file.Offset(withDoc(c.Pos(), g))
			}
		}
	}
	return at
}

// withDoc returns where to remove an import from: its comment, left there,
// would be about what comes next. A directive such as go:generate is not about
// the import.
func withDoc(at token.Pos, doc *ast.CommentGroup) token.Pos {
	if doc == nil || slices.ContainsFunc(doc.List, func(c *ast.Comment) bool { return strings.HasPrefix(c.Text, "//go:") }) {
		return at
	}
	return doc.Pos()
}

// allIn reports whether every import of a declaration is unused.
func allIn(d *ast.GenDecl, unused map[*ast.ImportSpec]bool) bool {
	return !slices.ContainsFunc(d.Specs, func(s ast.Spec) bool { return !unused[s.(*ast.ImportSpec)] })
}

// lineOf returns the whole lines, with their ends, that a range is on.
func lineOf(src []byte, start, end int) (from, to int) {
	from, to = bytes.LastIndexByte(src[:start], '\n')+1, len(src)
	if i := bytes.IndexByte(src[end:], '\n'); i >= 0 {
		to = end + i + 1
	}
	return from, to
}

// lacking returns the paths that no import of the file that stays gives a
// name: a second one of a package is a finding of staticcheck/ST1019.
func lacking(f *ast.File, paths []string, unused map[*ast.ImportSpec]bool) []string {
	return slices.DeleteFunc(paths, func(path string) bool {
		return slices.ContainsFunc(f.Imports, func(i *ast.ImportSpec) bool {
			p, _ := strconv.Unquote(i.Path.Value)
			return p == path && givesName(i) && !unused[i]
		})
	})
}

// missing returns the paths of the standard library's packages that the
// undefined names mean, when only one package has all that is taken from it.
func missing(f *ast.File, undefined map[string]map[int]bool, file *token.File) []string {
	if len(undefined) == 0 {
		return nil
	}
	symbols := map[string][]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if x, ok := sel.X.(*ast.Ident); ok && undefined[x.Name][file.Offset(x.Pos())] {
				symbols[x.Name] = append(symbols[x.Name], sel.Sel.Name)
			}
		}
		return true
	})
	var out []string
	for _, name := range slices.Sorted(maps.Keys(symbols)) {
		if found := stdsymbols.Packages(name, symbols[name]); len(found) == 1 {
			out = append(out, found[0])
		}
	}
	return out
}

// importing returns the edits that add imports of the standard library. A
// single import becomes a group, as goimports does it.
func importing(src []byte, f *ast.File, paths []string, unused map[*ast.ImportSpec]bool, file *token.File) []report.Edit {
	if len(paths) == 0 {
		return nil
	}
	specs := `"` + strings.Join(paths, "\"\n\t\"") + `"`
	alone := "import " + specs + "\n"
	if len(paths) > 1 {
		alone = "import (\n\t" + specs + "\n)\n"
	}
	insert := func(at int, text string) report.Edit { return report.Edit{Start: at, End: at, Text: text} }
	if len(f.Imports) == 0 {
		_, at := lineOf(src, file.Offset(f.Name.Pos()), file.Offset(f.Name.End()))
		if src[at-1] != '\n' {
			alone = "\n" + alone
		}
		return []report.Edit{insert(at, "\n"+alone)}
	}
	d := f.Decls[0].(*ast.GenDecl) // imports are first
	if allIn(d, unused) {
		return []report.Edit{insert(startOf(src, d.Pos(), d.Doc, f.Comments, file), alone)}
	}
	if at, ok := ParseText(src).aside(file.Offset(d.Pos())); ok {
		return []report.Edit{insert(at, alone+"\n")}
	}
	first := d.Specs[0].(*ast.ImportSpec)
	if domain, _, _ := strings.Cut(strings.Trim(first.Path.Value, "`\""), "/"); strings.Contains(domain, ".") {
		specs += "\n" // other packages stay a group of their own
	}
	if d.Lparen.IsValid() {
		at := file.Offset(d.Lparen) + 1
		if _, end := lineOf(src, at, at); file.Offset(first.Pos()) >= end {
			return []report.Edit{insert(end, "\t"+specs+"\n")} // a comment stays beside the parenthesis
		}
		return []report.Edit{insert(at, "\n\t"+specs+"\n\t")}
	}
	_, end := lineOf(src, file.Offset(d.Pos()), file.Offset(d.End()))
	return []report.Edit{{Start: file.Offset(d.Pos()), End: file.Offset(first.Pos()), Text: "import (\n\t" + specs + "\n\t"}, insert(end, ")\n")}
}
