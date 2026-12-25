package baseline

import (
	"go/ast"
	"go/token"
	"path/filepath"
	"strings"
)

// Decls names the package-level declarations of a file.
type Decls struct {
	// Test: the file is of the external test package.
	Test  bool
	file  string
	spans []span
}

type span struct {
	from, to token.Position
	name     string
}

// DeclsOf reads the declarations of a file parsed with its comments. name is
// the file's.
func DeclsOf(fset *token.FileSet, f *ast.File, name string) *Decls {
	d := &Decls{file: filepath.Base(name)}
	d.Test = strings.HasSuffix(d.file, "_test.go") && strings.HasSuffix(f.Name.Name, "_test")
	add := func(name string, n ast.Node, doc *ast.CommentGroup) {
		// Both can repeat in a package.
		if name == "init" || name == "_" || strings.HasSuffix(name, "._") {
			name += FileMark + d.file
		}
		from := n.Pos()
		if doc != nil {
			from = doc.Pos()
		}
		d.spans = append(d.spans, span{fset.PositionFor(from, false), fset.PositionFor(n.End(), false), name})
	}
	for _, decl := range f.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			add(funcName(decl), decl, decl.Doc)
		case *ast.GenDecl:
			// In a group, what is not in one of its parts goes by the first.
			first := ""
			for _, s := range decl.Specs {
				name, doc := specName(s)
				if name == "" {
					continue
				}
				if first == "" {
					first = name
				}
				if decl.Lparen.IsValid() {
					add(name, s, doc)
				}
			}
			if first != "" {
				add(first, decl, decl.Doc)
			}
		}
	}
	return d
}

// FileMark is before the file in a declaration that names one.
const FileMark = "@"

// clause is what a //golyze:ignore-file comment stands above, and no name.
const clause = "package" + FileMark

// WholeFile is where the //golyze:ignore-file comments of a file count, as in
// `package@a.go`. Were it `@a.go`, a comment for one import, which has that
// place, could become one for the whole file without a new approval.
func WholeFile(name string) string { return clause + filepath.Base(name) }

func forFile(e Entry) bool { return strings.HasPrefix(e.Decl, clause) }

// At names the declaration at a position of the file as written: `Open`,
// `(*Client).Close`, or the first name of `var a, b int`. `init` functions and
// `_` also name the file, as in `init@a.go`, and what is outside a declaration
// has only the file.
func (d *Decls) At(line, column int) string {
	after := func(p token.Position) bool { return line > p.Line || line == p.Line && column >= p.Column }
	beside := ""
	for _, s := range d.spans {
		switch {
		case !after(s.from):
		case !after(s.to):
			return s.name
		case beside == "" && line == s.to.Line:
			beside = s.name // a comment at the end of the line
		}
	}
	if beside != "" {
		return beside
	}
	return FileMark + d.file
}

// Lines returns the first and last line of what At gives a name to, in a file of
// so many lines. It is false when the file has none of that name.
func (d *Decls) Lines(name string, count int) (from, to int, ok bool) {
	if name == FileMark+d.file {
		return 1, count, true
	}
	for _, s := range d.spans {
		if s.name != name {
			continue
		}
		if !ok {
			from, to, ok = s.from.Line, s.to.Line, true
		}
		from, to = min(from, s.from.Line), max(to, s.to.Line)
	}
	return from, to, ok
}

func funcName(f *ast.FuncDecl) string {
	if f.Recv == nil || len(f.Recv.List) == 0 {
		return f.Name.Name
	}
	star, t := "", ast.Unparen(f.Recv.List[0].Type)
	if p, ok := t.(*ast.StarExpr); ok {
		star, t = "*", ast.Unparen(p.X)
	}
	// Without type parameters, whose names say nothing.
	switch x := t.(type) {
	case *ast.IndexExpr:
		t = x.X
	case *ast.IndexListExpr:
		t = x.X
	}
	name := "_"
	if id, ok := t.(*ast.Ident); ok {
		name = id.Name
	}
	return "(" + star + name + ")." + f.Name.Name
}

func specName(s ast.Spec) (string, *ast.CommentGroup) {
	switch s := s.(type) {
	case *ast.TypeSpec:
		return s.Name.Name, s.Doc
	case *ast.ValueSpec:
		for _, n := range s.Names {
			if n.Name != "_" {
				return n.Name, s.Doc
			}
		}
		return "_", s.Doc
	}
	return "", nil // an import
}
