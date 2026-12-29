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
	spans []Span
}

// Span is where a declaration is in its file, with the comment above it.
type Span struct {
	From, To token.Position
	Name     string
	// Group: it has others in parentheses, and the name of the first.
	Group bool
}

// Spans lists the declarations, those in a group before it.
func (d *Decls) Spans() []Span { return d.spans }

// DeclsOf reads the declarations of a file parsed with its comments. name is
// the file's.
func DeclsOf(fset *token.FileSet, f *ast.File, name string) *Decls {
	d := &Decls{file: filepath.Base(name)}
	d.Test = strings.HasSuffix(d.file, "_test.go") && strings.HasSuffix(f.Name.Name, "_test")
	add := func(name string, n ast.Node, doc *ast.CommentGroup, group bool) {
		if repeats(name) {
			name += FileMark + d.file
		}
		from := n.Pos()
		if doc != nil {
			from = doc.Pos()
		}
		d.spans = append(d.spans, Span{fset.PositionFor(from, false), fset.PositionFor(n.End(), false), name, group})
	}
	for _, decl := range f.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			add(funcName(decl), decl, decl.Doc, false)
		case *ast.GenDecl:
			// In a group, what belongs to none of its parts goes by the first.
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
					add(name, s, doc, false)
				}
			}
			if first != "" {
				add(first, decl, decl.Doc, decl.Lparen.IsValid())
			}
		}
	}
	return d
}

// repeats reports whether a package can declare a name several times in one build.
func repeats(name string) bool {
	return name == "init" || name == "_" || strings.HasSuffix(name, "._")
}

// FileMark is before the file in a declaration that names one.
const FileMark = "@"

// At names the declaration at a position of the file as written: `Open`,
// `(*Client).Close`, or the first name of `var a, b int`. `init` functions and
// `_` also name the file, as in `init@a.go`, and what is outside a declaration
// has only the file.
func (d *Decls) At(line, column int) string {
	if s, ok := Find(d.spans, func(s Span) Span { return s }, line, column); ok {
		return s.Name
	}
	return FileMark + d.file
}

// Find returns the declaration that a position belongs to, of those of a file in the
// order of Spans: the one around it, or for a comment at the end of a line the one that
// ends there. In a group, the one that ends there comes before the group.
func Find[T any](decls []T, span func(T) Span, line, column int) (found T, ok bool) {
	after := func(p token.Position) bool { return line > p.Line || line == p.Line && column >= p.Column }
	from := 0 // where found starts
	for _, d := range decls {
		s := span(d)
		switch {
		case !after(s.From):
		case !after(s.To):
			if ok && s.Group && from > s.From.Offset {
				return found, true
			}
			return d, true
		case !ok && line == s.To.Line:
			found, from, ok = d, s.From.Offset, true
		}
	}
	return found, ok
}

// Lines returns the first and last line of what At gives a name to, in a file of
// so many lines. It is false when the file has none of that name.
func (d *Decls) Lines(name string, count int) (from, to int, ok bool) {
	if name == FileMark+d.file {
		return 1, count, true
	}
	for _, s := range d.spans {
		if s.Name != name {
			continue
		}
		if !ok {
			from, to, ok = s.From.Line, s.To.Line, true
		}
		from, to = min(from, s.From.Line), max(to, s.To.Line)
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
