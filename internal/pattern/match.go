package pattern

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/scanner"
	"go/token"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

const (
	varPrefix  = "__golyze_mv_"
	listPrefix = "__golyze_mvs_"
)

var metavar = regexp.MustCompile(`\$(\*?)([A-Za-z_][A-Za-z0-9_]*)`)

// compiled is a parsed pattern.
type compiled struct {
	src  string
	root ast.Node // a single node to match
	// pair is the other thing that root, a labeled statement such as
	// Timeout: $_, is written like: a key and its value in a composite literal.
	pair *ast.KeyValueExpr
	list []ast.Stmt // instead of root, a statement sequence to find in a list of statements
	vars []string
	// marks is that of the matchers.
	marks bool
}

// compile parses a pattern as an expression, then as statements, then as a key
// and its value, then as declarations. Metavariables become identifiers the
// matcher recognizes.
func compile(src string) (*compiled, error) {
	c := &compiled{src: src}
	anon := 0
	text, err := replaceMetavars(src, func(_ string, m []string) (string, error) {
		if m == nil {
			return "", nil // the parser reports the $
		}
		name := m[2]
		if name == "_" {
			anon++
			name = fmt.Sprintf("_%d", anon)
		} else if !slices.Contains(c.vars, name) {
			c.vars = append(c.vars, name)
		}
		if m[1] == "*" {
			return listPrefix + name, nil
		}
		return varPrefix + name, nil
	})
	if err != nil {
		return nil, err
	}
	if e, err := parser.ParseExpr(text); err == nil {
		c.root = e
		return c, nil
	}
	pair, err := parsePair(text)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	if f, err := parser.ParseFile(fset, "", "package p; func _() {\n"+text+"\n}", 0); err == nil {
		body := f.Decls[0].(*ast.FuncDecl).Body.List
		switch {
		case len(body) == 1:
			switch s := body[0].(type) {
			case *ast.ExprStmt:
				c.root = s.X
			case *ast.DeclStmt:
				// Only a function has a DeclStmt; the GenDecl in it is also
				// what a package has.
				c.root = s.Decl
			case *ast.LabeledStmt:
				c.root, c.pair = s, pair
			default:
				c.root = s
			}
		case len(body) > 1:
			c.list = body
		default:
			return nil, fmt.Errorf("empty pattern")
		}
		return c, nil
	}
	if pair != nil {
		c.root = pair
		return c, nil
	}
	f, err := parser.ParseFile(fset, "", "package p\n"+text, 0)
	if err != nil {
		return nil, fmt.Errorf("not a Go expression, statement or declaration: %v", err)
	}
	if len(f.Decls) != 1 {
		return nil, fmt.Errorf("a pattern holds one declaration")
	}
	c.root = f.Decls[0]
	// A pattern of one import is matched as its spec: as a declaration, it
	// would not be found in a group.
	if d, ok := c.root.(*ast.GenDecl); ok && d.Tok == token.IMPORT && len(d.Specs) == 1 {
		c.root = d.Specs[0]
	}
	return c, nil
}

// parsePair returns the key and its value that text is as an element of a
// composite literal, and nil when it is something else.
func parsePair(text string) (*ast.KeyValueExpr, error) {
	// An element on a line of its own needs a comma, which a comment after it
	// would hide.
	var s scanner.Scanner
	file := token.NewFileSet().AddFile("", -1, len(text))
	s.Init(file, []byte(text), nil, 0)
	end, comma := 0, ","
	for _, tok, lit := s.Scan(); tok != token.EOF; _, tok, lit = s.Scan() {
		if tok == token.SEMICOLON && lit == "\n" {
			continue // the end of a line
		}
		if end, comma = file.Offset(s.End()), ","; tok == token.COMMA {
			comma = ""
		}
	}
	e, err := parser.ParseExpr("_{" + text[:end] + comma + text[end:] + "\n}")
	if err != nil {
		return nil, nil
	}
	lit, ok := e.(*ast.CompositeLit)
	if !ok {
		return nil, nil
	}
	i := slices.IndexFunc(lit.Elts, func(e ast.Expr) bool { _, ok := e.(*ast.KeyValueExpr); return ok })
	if i < 0 {
		return nil, nil
	}
	if len(lit.Elts) > 1 {
		return nil, errors.New("several elements of a literal are no pattern; write one key and its value, as in Timeout: $_, or the literal around them, as in http.Client{$*_, Timeout: $_, $*_}")
	}
	pair := lit.Elts[i].(*ast.KeyValueExpr)
	for _, e := range []ast.Expr{pair.Key, pair.Value} {
		if _, ok := listName(e); ok {
			return nil, errors.New("a key and its value are one expression each; write $_ or $x for them, not $*_ or $*x")
		}
	}
	return pair, nil
}

// replaceMetavars puts what replace returns in place of each metavariable of
// src, but not in string and rune literals and comments, where a $ is plain
// text. replace is called for each $ of the code, with the code before it and
// the match of metavar at it, which is nil when the $ starts none: that $ stays.
func replaceMetavars(src string, replace func(before string, m []string) (string, error)) (string, error) {
	var out strings.Builder
	var s scanner.Scanner
	file := token.NewFileSet().AddFile("", -1, len(src))
	s.Init(file, []byte(src), nil, 0)
	done := 0
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		at := file.Offset(pos)
		if tok != token.ILLEGAL || lit != "$" || at < done {
			continue
		}
		m := metavar.FindStringSubmatch(src[at:])
		if m != nil && !strings.HasPrefix(src[at:], m[0]) {
			m = nil
		}
		with, err := replace(src[:at], m)
		if err != nil {
			return "", err
		}
		if m == nil {
			continue
		}
		out.WriteString(src[done:at] + with)
		done = at + len(m[0])
	}
	out.WriteString(src[done:])
	return out.String(), nil
}

// binding is what metavariables matched, in the order they did. The matcher
// undoes the bindings of a failed attempt by cutting the list: a map per
// attempt cost most of the time of a run with many rules.
type binding []boundVar

type boundVar struct {
	name string
	node ast.Node
}

// get returns what the metavariable name matched, or nil.
func (b binding) get(name string) ast.Node {
	for _, v := range b {
		if v.name == name {
			return v.node
		}
	}
	return nil
}

type listMatch []ast.Node // the elements a $*x matched

func (listMatch) Pos() token.Pos { return token.NoPos }
func (listMatch) End() token.Pos { return token.NoPos }

type matcher struct {
	fset *token.FileSet
	b    binding
	// marks: note what the matcher does not compare, for a fix.
	marks bool
	// nearest is where the pattern is whose $*x take as few elements as they
	// can, and nodes are the elements that it is compared with.
	nearest uintptr
	nodes   listMatch
}

func varName(n ast.Node) (string, bool) {
	id, ok := n.(*ast.Ident)
	if !ok {
		return "", false
	}
	return strings.CutPrefix(id.Name, varPrefix)
}

func listName(n ast.Node) (string, bool) {
	switch n := n.(type) {
	case *ast.Ident:
		return strings.CutPrefix(n.Name, listPrefix)
	case *ast.ExprStmt:
		return listName(n.X)
	case *ast.Field:
		if len(n.Names) == 0 {
			return listName(n.Type)
		}
	}
	return "", false
}

func (m *matcher) text(n ast.Node) string {
	if l, ok := n.(listMatch); ok {
		var parts []string
		for _, e := range l {
			parts = append(parts, m.text(e))
		}
		return strings.Join(parts, ", ")
	}
	if f, ok := n.(*ast.Field); ok {
		var names []string
		for _, name := range f.Names {
			names = append(names, name.Name)
		}
		text := strings.TrimSpace(strings.Join(names, ", ") + " " + m.text(f.Type))
		if f.Tag != nil {
			text += " " + f.Tag.Value
		}
		return text
	}
	var buf bytes.Buffer
	_ = printer.Fprint(&buf, m.fset, n)
	return buf.String()
}

// sameText reports whether a and b print as the same source text. Printing
// allocates kilobytes, so names that differ settle most comparisons without.
func (m *matcher) sameText(a, b ast.Node) bool {
	if namesDiffer(a, b) || namesDiffer(b, a) {
		return false
	}
	if _, ok := a.(*ast.Ident); ok {
		if _, ok := b.(*ast.Ident); ok {
			return true
		}
	}
	return m.text(a) == m.text(b)
}

// namesDiffer reports whether a is a name, plain or selected, and b an
// expression that is not one or has another name in it. When it is false the
// texts can still differ, as in line breaks.
func namesDiffer(a, b ast.Node) bool {
	if _, ok := b.(ast.Expr); !ok {
		return false
	}
	switch a := a.(type) {
	case *ast.Ident:
		b, ok := b.(*ast.Ident)
		return !ok || a.Name != b.Name
	case *ast.SelectorExpr:
		b, ok := b.(*ast.SelectorExpr)
		return !ok || a.Sel.Name != b.Sel.Name || namesDiffer(a.X, b.X)
	}
	return false
}

func (m *matcher) bind(name string, n ast.Node) bool {
	if strings.HasPrefix(name, "_") {
		if m.marks {
			m.b = append(m.b, boundVar{unnamed, n})
		}
		return true
	}
	if prev := m.b.get(name); prev != nil {
		if !m.sameText(prev, n) {
			return false
		}
		if m.marks {
			m.b = append(m.b, boundVar{repeated + name, n})
		}
		return true
	}
	m.b = append(m.b, boundVar{name, n})
	return true
}

// The matcher skips these fields, so it has to name their deprecated types.
//
//golyze:ignore staticcheck/SA1019 the parser still fills them in
var (
	posType   = reflect.TypeOf(token.NoPos)
	objType   = reflect.TypeFor[*ast.Object]()
	scopeType = reflect.TypeFor[*ast.Scope]()
	cgType    = reflect.TypeFor[*ast.CommentGroup]()
	nodeType  = reflect.TypeFor[ast.Node]()
)

// statementVar returns the metavariable that stands for a whole statement of a
// pattern. The parser makes it a statement of one expression.
// A case or select clause is an ast.Stmt, but no statement of Go.
func statementVar(n ast.Node) (ast.Expr, bool) {
	if s, ok := n.(*ast.ExprStmt); ok {
		if _, ok := varName(s.X); ok {
			return s.X, true
		}
	}
	return nil, false
}

// match compares a pattern node with a syntax node.
func (m *matcher) match(p, n ast.Node) bool {
	if name, ok := varName(p); ok {
		if n == nil || reflect.ValueOf(n).IsNil() {
			return false
		}
		return m.bind(name, n)
	}
	return m.value(reflect.ValueOf(p), reflect.ValueOf(n))
}

func (m *matcher) value(p, n reflect.Value) bool {
	if p.Kind() == reflect.Interface {
		if p.IsNil() {
			return n.IsNil()
		}
		if n.IsNil() {
			if pn, ok := p.Interface().(ast.Node); ok {
				if _, isVar := varName(pn); isVar {
					return false
				}
			}
			return false
		}
		if pn, ok := p.Interface().(ast.Node); ok {
			if _, isVar := varName(pn); isVar {
				return m.match(pn, n.Interface().(ast.Node))
			}
			// A call or another expression statement is compared below, which
			// binds the expression: the conditions on types and objects need it.
			if x, ok := statementVar(pn); ok {
				if s, ok := n.Interface().(ast.Stmt); ok {
					switch s.(type) {
					case *ast.ExprStmt: // compared below
					case *ast.CaseClause, *ast.CommClause:
						return false
					default:
						return m.match(x, s)
					}
				}
			}
		}
		p, n = p.Elem(), n.Elem()
	}
	if p.Type() != n.Type() {
		return false
	}
	switch p.Kind() {
	case reflect.Pointer:
		if p.IsNil() || n.IsNil() {
			return p.IsNil() == n.IsNil()
		}
		if pn, ok := p.Interface().(ast.Node); ok {
			if _, isVar := varName(pn); isVar {
				return m.match(pn, n.Interface().(ast.Node))
			}
		}
		if m.marks {
			m.mark(p.Interface(), n.Interface())
		}
		return m.value(p.Elem(), n.Elem())
	case reflect.Struct:
		for i := range p.NumField() {
			switch p.Field(i).Type() {
			case posType, objType, scopeType, cgType:
				continue
			}
			if !m.value(p.Field(i), n.Field(i)) {
				return false
			}
		}
		return true
	case reflect.Slice:
		return m.slice(p, n, 0, 0)
	case reflect.String, reflect.Int, reflect.Bool:
		if p.Type() == reflect.TypeFor[token.Token]() || p.Kind() != reflect.String {
			return p.Interface() == n.Interface()
		}
		return p.String() == n.String()
	default:
		return reflect.DeepEqual(p.Interface(), n.Interface())
	}
}

// slice matches lists, where a $*x element takes any number of elements.
func (m *matcher) slice(p, n reflect.Value, i, j int) bool {
	if i == p.Len() {
		return j == n.Len()
	}
	pe := p.Index(i)
	if pe.CanInterface() {
		if pn, ok := pe.Interface().(ast.Node); ok && pe.Type().Implements(nodeType) {
			if name, ok := listName(pn); ok {
				// The elements after this one take at least one each, and
				// exactly one each when none of them is a $*x.
				rest, lists := restLen(p, i+1)
				shortest := j
				if !lists {
					shortest = max(j, n.Len()-rest)
				}
				bound := len(m.b)
				nearest := m.nearest != 0 && p.Pointer() == m.nearest
				longest := n.Len() - rest
				for less := range max(0, longest-shortest+1) {
					k := longest - less
					if nearest {
						k = shortest + less
					}
					var elems listMatch
					if nearest {
						elems = m.nodes[j:k:k]
					}
					for x := j; !nearest && x < k && (m.marks || !strings.HasPrefix(name, "_")); x++ {
						elems = append(elems, n.Index(x).Interface().(ast.Node))
					}
					if m.bind(name, elems) && m.slice(p, n, i+1, k) {
						return true
					}
					m.b = m.b[:bound]
				}
				return false
			}
		}
	}
	if j == n.Len() {
		return false
	}
	bound := len(m.b)
	if m.value(pe, n.Index(j)) && m.slice(p, n, i+1, j+1) {
		return true
	}
	m.b = m.b[:bound]
	return false
}

// restLen counts the elements of p from i on that match exactly one element,
// and reports whether the others, the $*x, exist.
func restLen(p reflect.Value, i int) (single int, lists bool) {
	for ; i < p.Len(); i++ {
		if pn, ok := p.Index(i).Interface().(ast.Node); ok {
			if _, ok := listName(pn); ok {
				lists = true
				continue
			}
		}
		single++
	}
	return single, lists
}

// matchAt returns the first of the candidates at node n.
func (c *compiled) matchAt(fset *token.FileSet, n ast.Node, bound binding) (b binding, ok bool) {
	c.candidates(fset, n, bound, false, func(first binding, _ []ast.Stmt) bool {
		b, ok = first, true
		return false
	})
	return b, ok
}

// candidates calls yield with the matches of the pattern at node n until it
// returns false; the binding is overwritten when it returns true. The names in
// bound must match the same source text as they did there.
//
// A node matches at most once. A statement sequence gives the longest match
// from each statement of a block or of a case or select clause, with the statements it spans, as a shorter
// one would hide what not-has looks for. With every, it gives the shorter
// matches too, for has, which asks whether any match will do.
func (c *compiled) candidates(fset *token.FileSet, n ast.Node, bound binding, every bool, yield func(binding, []ast.Stmt) bool) {
	if c.root != nil {
		root := c.rootFor(n)
		// has tries every node inside a match, so other types leave early.
		if _, isVar := varName(root); !isVar && reflect.TypeOf(root) != reflect.TypeOf(n) {
			return
		}
		m := &matcher{fset: fset, b: slices.Clone(bound), marks: c.marks}
		if m.match(root, n) {
			yield(m.b, nil)
		}
		return
	}
	stmts, ok := stmtList(n)
	if !ok {
		return
	}
	m := &matcher{fset: fset, b: slices.Clone(bound)}
	pl := reflect.ValueOf(c.list)
	nl := reflect.ValueOf(stmts)
	// After a leading $*x, a later start would only cut statements off the match.
	_, open := listName(c.list[0])
	last := c.list[len(c.list)-1]
	_, openEnd := listName(last)
	_, anyLast := statementVar(last)
	anyLast = anyLast || openEnd
	for first := range stmts {
		// The first statement binds the same for every end.
		m.b = m.b[:len(bound)]
		matched := 0
		if !open {
			if !m.value(pl.Index(0), nl.Index(first)) {
				continue
			}
			matched = 1
		}
		head := len(m.b)
		for end := len(stmts); end > first; end-- {
			if !anyLast && reflect.TypeOf(last) != reflect.TypeOf(stmts[end-1]) {
				continue
			}
			m.b = m.b[:head]
			if m.slice(pl, nl.Slice(first, end), matched, matched) {
				if !yield(m.b, stmts[first:end]) {
					return
				}
				if every {
					continue
				}
				if open {
					return
				}
				break
			}
		}
	}
}

// rootFor returns what to compare n with: root, or pair for a key and its value.
func (c *compiled) rootFor(n ast.Node) ast.Node {
	if c.pair != nil {
		if _, ok := n.(*ast.KeyValueExpr); ok {
			return c.pair
		}
	}
	return c.root
}

// stmtList returns the statements of a node that has a list of them.
func stmtList(n ast.Node) ([]ast.Stmt, bool) {
	if block, ok := n.(*ast.BlockStmt); ok {
		return block.List, true
	}
	return clauseBody(n)
}

// clauseBody returns the statements of a case or select clause, which are in
// no ast.BlockStmt.
func clauseBody(n ast.Node) ([]ast.Stmt, bool) {
	switch n := n.(type) {
	case *ast.CaseClause:
		return n.Body, true
	case *ast.CommClause:
		return n.Body, true
	}
	return nil, false
}

// subscribe returns a value of each node type the pattern starts at, and none
// when it starts at any node.
func (c *compiled) subscribe() []ast.Node {
	if c.root != nil {
		if _, isVar := varName(c.root); isVar {
			return nil
		}
		if c.pair != nil {
			return []ast.Node{c.root, c.pair}
		}
		return []ast.Node{c.root}
	}
	return []ast.Node{(*ast.BlockStmt)(nil), (*ast.CaseClause)(nil), (*ast.CommClause)(nil)}
}
