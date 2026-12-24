package rename

import (
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"strconv"
	"strings"

	"github.com/golyze/golyze/internal/suppress"
)

// Named is a rule ID in a golyze.yaml or in a //golyze:ignore comment.
type Named struct {
	ID   string
	Line int
	at   int // in a comment, from the start of the file
}

// InComments lists the rules that the comments of a Go file name. It reads tokens,
// so a file that does not parse has them too.
func InComments(src []byte) []Named {
	if !strings.Contains(string(src), "golyze:ignore") {
		return nil
	}
	var out []Named
	fset := token.NewFileSet()
	file := fset.AddFile("", -1, len(src))
	var s scanner.Scanner
	s.Init(file, src, func(token.Position, string) {}, scanner.ScanComments)
	for {
		pos, tok, text := s.Scan()
		if tok == token.EOF {
			return out
		}
		if tok != token.COMMENT {
			continue
		}
		start := fset.PositionFor(pos, false)
		for _, r := range suppress.RulesIn(text) {
			at := start.Offset + r.Pos.Offset
			if strings.HasPrefix(string(src[at:]), r.ID) {
				out = append(out, Named{r.ID, start.Line, at})
			}
		}
	}
}

// Comments renames the rules that the comments of a Go file name.
func Comments(src []byte, ids IDs) []byte {
	var edits []edit
	for _, n := range InComments(src) {
		if to := ids[n.ID]; to != "" {
			edits = append(edits, edit{n.at, n.ID, to})
		}
	}
	if len(edits) == 0 {
		return src
	}
	return apply(src, edits)
}

const analysisPath = "golang.org/x/tools/go/analysis"

// analyzerNames finds the names in the analysis.Analyzer literals of a Go file.
func analyzerNames(src []byte) []edit {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	local := ""
	for _, imp := range f.Imports {
		if path, _ := strconv.Unquote(imp.Path.Value); path == analysisPath {
			local = "analysis"
			if imp.Name != nil {
				local = imp.Name.Name
			}
		}
	}
	isAnalyzer := func(t ast.Expr) bool {
		if star, ok := t.(*ast.StarExpr); ok {
			t = star.X
		}
		switch t := t.(type) {
		case *ast.Ident:
			return local == "." && t.Name == "Analyzer"
		case *ast.SelectorExpr:
			x, ok := t.X.(*ast.Ident)
			return ok && local != "" && x.Name == local && t.Sel.Name == "Analyzer"
		}
		return false
	}
	var out []edit
	add := func(lit *ast.CompositeLit) {
		for _, e := range lit.Elts {
			kv, ok := e.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, isIdent := kv.Key.(*ast.Ident)
			value, isLit := kv.Value.(*ast.BasicLit)
			if isIdent && isLit && key.Name == "Name" && value.Kind == token.STRING {
				if name, err := strconv.Unquote(value.Value); err == nil {
					out = append(out, edit{at: fset.PositionFor(value.Pos(), false).Offset, old: value.Value, new: name})
				}
			}
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if isAnalyzer(lit.Type) {
			add(lit)
		}
		// In []*analysis.Analyzer{{...}} the elements have no type.
		elem := ast.Expr(nil)
		switch t := lit.Type.(type) {
		case *ast.ArrayType:
			elem = t.Elt
		case *ast.MapType:
			elem = t.Value
		}
		if elem != nil && isAnalyzer(elem) {
			for _, e := range lit.Elts {
				if kv, ok := e.(*ast.KeyValueExpr); ok {
					e = kv.Value
				}
				if in, ok := e.(*ast.CompositeLit); ok && in.Type == nil {
					add(in)
				}
			}
		}
		return true
	})
	return out
}

// AnalyzersAs gives the analyzers in a Go file the names that they have in now, by
// their order, and returns the names by the old ones. It is false when now has more
// or less of them, when one name would become two, or when one is empty.
func AnalyzersAs(now, src []byte) ([]byte, map[string]string, bool) {
	was, is := analyzerNames(src), analyzerNames(now)
	if len(was) != len(is) {
		return nil, nil, false
	}
	names := map[string]string{}
	var edits []edit
	for i, n := range was {
		if to, ok := names[n.new]; n.new == "" || is[i].new == "" || ok && to != is[i].new {
			return nil, nil, false
		}
		names[n.new] = is[i].new
		if n.old != is[i].old {
			edits = append(edits, edit{n.at, n.old, is[i].old})
		}
	}
	return apply(src, edits), names, true
}

// Analyzer gives an analyzer in a Go file another name, and leaves every other
// place with the name alone.
func Analyzer(src []byte, old, name string) []byte {
	var edits []edit
	for _, n := range analyzerNames(src) {
		if n.new == old {
			quote := n.old[:1]
			edits = append(edits, edit{n.at, n.old, quote + name + quote})
		}
	}
	return apply(src, edits)
}
