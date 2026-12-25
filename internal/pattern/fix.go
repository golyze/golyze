package pattern

import (
	"cmp"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/tools/go/ast/inspector"
)

// template is the `fix` of a rule: code with metavariables that replaces a
// match.
type template struct {
	// src is a file that holds the code from start to end, with an identifier
	// in place of each metavariable.
	src        string
	start, end int
	file       *token.File
	// expr: the code is an expression. Otherwise it is statements, or a
	// declaration when the pattern is one.
	expr  bool
	holes []hole
}

// hole is where a metavariable stands in the code.
type hole struct {
	name string
	use  use
	// at is the identifier, or for a list the statement or field made of it.
	at inspector.Cursor
	// start and end are offsets in src.
	start, end int
}

// use is what a metavariable stands for.
type use string

const (
	oneNode     use = "one expression"
	expressions use = "a list of expressions"
	statements  use = "a list of statements"
	fields      use = "a list of parameters or fields"
)

// useOf returns the metavariable that n is, or that n as a statement or a
// field is made of.
func useOf(n ast.Node) (name string, u use, ok bool) {
	if name, ok := varName(n); ok {
		return name, oneNode, true
	}
	name, ok = listName(n)
	switch n.(type) {
	case *ast.ExprStmt:
		return name, statements, ok
	case *ast.Field:
		return name, fields, ok
	}
	return name, expressions, ok
}

// uses returns what the metavariables of a pattern stand for.
func (c *compiled) uses() map[string][]use {
	out := map[string][]use{}
	visit := func(n ast.Node) bool {
		if n == nil {
			return false
		}
		name, u, ok := useOf(n)
		if ok {
			out[name] = append(out[name], u)
		}
		return !ok
	}
	if c.root != nil {
		ast.Inspect(c.root, visit)
	}
	for _, s := range c.list {
		ast.Inspect(s, visit)
	}
	return out
}

// errPairFix: the fix is parsed as what replaces a statement, and dropping the
// key of an element could compile and mean something else.
var errPairFix = errors.New("golyze replaces no key and its value; use the literal around them as the pattern")

// parseFix parses the fix of a rule with the pattern p.
func parseFix(src string, p *compiled) (*template, error) {
	text, err := placeholders(strings.TrimSpace(src))
	if err != nil {
		return nil, err
	}
	if text == "" {
		return nil, errors.New("the code is empty")
	}
	if _, ok := p.root.(*ast.KeyValueExpr); ok {
		return nil, errPairFix
	}
	var t *template
	if declares(p.root) {
		t, err = parseTemplate("package p\n", text, "\n", declaration)
	} else if t, err = parseTemplate("package p; var _ = ", text, "\n", expression); err != nil {
		t, err = parseTemplate("package p; func _() {\n", text, "\n}", body)
	}
	if err != nil {
		return nil, err
	}
	known := p.uses()
	for _, h := range t.holes {
		mv := "$" + h.name
		if h.use != oneNode {
			mv = "$*" + h.name
		}
		switch us := known[h.name]; {
		case us == nil:
			return nil, fmt.Errorf("%s is not a metavariable of the pattern", mv)
		case h.use != oneNode && h.at.ParentEdgeIndex() < 0:
			return nil, fmt.Errorf("%s stands where one expression belongs", mv)
		case !slices.Contains(us, h.use):
			return nil, fmt.Errorf("%s is %s in the pattern, and %s in the fix", mv, us[0], h.use)
		}
	}
	return t, nil
}

// declares reports whether only a declaration can replace a match of root. A
// var, const or type declaration can also be a statement of a function.
func declares(root ast.Node) bool {
	if d, ok := root.(*ast.GenDecl); ok {
		return d.Tok == token.IMPORT
	}
	switch root.(type) {
	case ast.Decl, *ast.ImportSpec:
		return true
	}
	return false
}

// placeholders puts an identifier in place of each metavariable of a fix.
func placeholders(src string) (string, error) {
	return replaceMetavars(src, func(before string, m []string) (string, error) {
		if m == nil {
			return "", errors.New("a $ without a name")
		}
		if r, _ := utf8.DecodeLastRuneInString(before); r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
			return "", fmt.Errorf("%s follows a name without a space; a metavariable cannot be a part of one", m[0])
		}
		star, name := m[1], m[2]
		if strings.HasPrefix(name, "_") {
			return "", fmt.Errorf("$%s%s is not bound to what it matched; give it a name that starts with a letter", star, name)
		}
		if star != "" {
			return listPrefix + name, nil
		}
		return varPrefix + name, nil
	})
}

// expression, body and declaration return the code of a file that
// parseTemplate wrapped a fix in.
func expression(f *ast.File) (ast.Node, error) {
	if len(f.Decls) == 1 {
		if d, ok := f.Decls[0].(*ast.GenDecl); ok && len(d.Specs) == 1 {
			if v := d.Specs[0].(*ast.ValueSpec).Values; len(v) == 1 {
				_, list := listName(v[0])
				outside := slices.ContainsFunc(f.Comments, func(g *ast.CommentGroup) bool { return g.Pos() < v[0].Pos() || g.Pos() >= v[0].End() })
				if !list && !outside {
					return v[0], nil
				}
			}
		}
	}
	return nil, errors.New("not one Go expression")
}

func body(f *ast.File) (ast.Node, error) {
	if len(f.Decls) != 1 {
		return nil, errors.New("not Go statements")
	}
	b := f.Decls[0].(*ast.FuncDecl).Body
	if len(b.List) == 0 {
		return nil, errors.New("the code is empty")
	}
	return b, nil
}

func declaration(f *ast.File) (ast.Node, error) {
	if len(f.Decls) != 1 {
		return nil, errors.New("the pattern is a declaration, and the fix is not one declaration")
	}
	return f.Decls[0], nil
}

func parseTemplate(prefix, text, suffix string, code func(*ast.File) (ast.Node, error)) (*template, error) {
	t := &template{src: prefix + text + suffix, start: len(prefix), end: len(prefix) + len(text)}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", t.src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		var list scanner.ErrorList
		if errors.As(err, &list) && len(list) > 0 {
			err = errors.New(list[0].Msg)
		}
		return nil, fmt.Errorf("not Go code that can replace the match: %w", err)
	}
	n, err := code(f)
	if err != nil {
		return nil, err
	}
	t.file = fset.File(f.FileStart)
	offset := t.file.Offset
	if _, ok := n.(ast.Expr); ok {
		t.expr, t.start, t.end = true, offset(n.Pos()), offset(n.End())
	}
	for _, g := range f.Comments {
		// With the line break, or what follows the match would be part of it.
		if last := g.List[len(g.List)-1]; offset(last.End()) == t.end && strings.HasPrefix(last.Text, "//") {
			t.end++
		}
	}
	inspector.New([]*ast.File{f}).Root().Inspect(nil, func(c inspector.Cursor) bool {
		n := c.Node()
		name, u, ok := useOf(n)
		if ok {
			t.holes = append(t.holes, hole{name: name, use: u, at: c, start: offset(n.Pos()), end: offset(n.End())})
		}
		return !ok
	})
	slices.SortFunc(t.holes, func(a, b hole) int { return cmp.Compare(a.start, b.start) })
	return t, nil
}
