package pattern

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ast/edge"
	"golang.org/x/tools/go/ast/inspector"
)

// replacer makes the fixes of one rule in one package.
type replacer struct {
	pass *env
	fix  *template
	// skipped is told why a match gets no fix; it can be nil.
	skipped func(error)
	sources map[*token.File]*source
}

// source is a file as it was parsed.
type source struct {
	file     *token.File
	text     []byte
	comments []*ast.Comment
}

// runAtWithFix is runAt for a rule that has a fix, and reports the same
// findings.
func (r *Rule) runAtWithFix(x *replacer, at inspector.Cursor) {
	pass, matched := x.pass, at.Node()
	at = r.subject(at)
	n := at.Node()
	var edits []analysis.TextEdit
	replace := func(b binding, stmts []ast.Stmt) {
		e, err := analysis.TextEdit{}, errPairFix
		if r.pattern.rootFor(n) == r.pattern.root {
			e, err = x.replace(b, at, stmts)
		}
		if err == nil {
			edits = append(edits, e)
		} else if x.skipped != nil {
			x.skipped(err)
		}
	}
	var found *analysis.Diagnostic
	r.pattern.candidates(pass.Fset, matched, nil, false, func(b binding, stmts []ast.Stmt) bool {
		m := &matcher{fset: pass.Fset, b: b}
		if !r.accepts(pass, m, at, stmts) {
			return len(r.has)+len(r.notHas) > 0
		}
		found = &analysis.Diagnostic{Pos: n.Pos(), End: n.End(), Message: r.message(m, b)}
		if stmts == nil {
			replace(b, nil)
		}
		return false
	})
	if found == nil {
		return
	}
	if r.pattern.root == nil {
		any := false
		list, _ := stmtList(n)
		r.pattern.nearest(pass.Fset, list, func(b binding, stmts []ast.Stmt) bool {
			ok := r.accepts(pass, &matcher{fset: pass.Fset, b: b}, at, stmts)
			if ok {
				any = true
				replace(b, stmts)
			}
			return ok
		})
		if !any && x.skipped != nil {
			x.skipped(errors.New("the conditions hold only for statements that go beyond the first end of the pattern"))
		}
	}
	if len(edits) > 0 {
		found.SuggestedFixes = []analysis.SuggestedFix{{Message: "Apply the fix of the rule.", TextEdits: edits}}
	}
	pass.Report(*found)
}

// nearest calls yield with the matches of a statement sequence to replace in a
// list of statements, or to look for what is inside, in the order of their
// starts. Each ends at the first statement where it can, unlike those of
// candidates: the code between two pairs of Lock and Unlock is in neither. When
// yield returns true, the next match starts after this one.
func (c *compiled) nearest(fset *token.FileSet, list []ast.Stmt, yield func(binding, []ast.Stmt) bool) {
	pl, nl := reflect.ValueOf(c.list), reflect.ValueOf(list)
	name, open := listName(c.list[0])
	_, openEnd := listName(c.list[len(c.list)-1])
	nodes := make(listMatch, len(list))
	for i, s := range list {
		nodes[i] = s
	}
	for first := 0; first < len(list); first++ {
		m := &matcher{fset: fset, marks: c.marks, nearest: pl.Pointer(), nodes: nodes[first:]}
		// The first statement binds the same for every end.
		matched := 0
		if !open {
			if !m.value(pl.Index(0), nl.Index(first)) {
				continue
			}
			matched = 1
		}
		head, end := len(m.b), first+1
		if openEnd {
			end = len(list)
		}
		for ; end <= len(list); end++ {
			m.b = m.b[:head]
			if m.slice(pl, nl.Slice(first, end), matched, matched) {
				break
			}
		}
		switch {
		case end > len(list):
			// After a leading $*x, a later start only cuts statements off, which
			// matters when the same statements have to be somewhere else too.
			if open && len(c.uses()[name]) == 1 {
				return
			}
		case yield(m.b, list[first:end]) || open:
			first = end - 1
		}
	}
}

// replace returns the edit that puts the fix in place of a match: of the node
// at, or of stmts, which are statements of it. An error says why there is none.
func (x *replacer) replace(b binding, at inspector.Cursor, stmts []ast.Stmt) (analysis.TextEdit, error) {
	start, end := at.Node().Pos(), at.Node().End()
	if len(stmts) > 0 {
		start, end = stmts[0].Pos(), stmts[len(stmts)-1].End()
	}
	src, err := x.source(start)
	if err != nil {
		return analysis.TextEdit{}, err
	}
	// A declaration in a function is a statement, and its fix can be others.
	if at.ParentEdgeKind() == edge.DeclStmt_Decl {
		at = at.Parent()
	}
	f := &filling{template: x.fix, src: src, b: b, start: start, end: end}
	text, err := f.fill()
	if err != nil {
		return analysis.TextEdit{}, err
	}
	expr := x.fix.expr && !f.statement
	var code ast.Node
	if len(stmts) == 0 {
		text, code, err = x.inPlace(text, at, src, expr)
	} else {
		code, err = parseStatements(text)
	}
	if err != nil {
		return analysis.TextEdit{}, err
	}
	// Outside a list of statements, what comes before and after has a say in what
	// can stand there. A comment at the end hides what follows on its line.
	if gofmtCanBreak(code) || !expr && (len(stmts) == 0 && !inList(at) || strings.Contains(text, "//")) {
		if err := src.staysFormatted(at, start, end, text); err != nil {
			return analysis.TextEdit{}, err
		}
	}
	for _, c := range src.comments {
		if start <= c.Pos() && c.Pos() < end && !slices.ContainsFunc(f.kept, func(s span) bool { return s.start <= c.Pos() && c.Pos() < s.end }) {
			line, _, _ := strings.Cut(c.Text, "\n")
			return analysis.TextEdit{}, fmt.Errorf("it would delete the comment %q", line)
		}
	}
	if text == src.between(start, end) {
		return analysis.TextEdit{}, errors.New("it changes nothing")
	}
	return analysis.TextEdit{Pos: start, End: end, NewText: []byte(text)}, nil
}

func (x *replacer) source(pos token.Pos) (*source, error) {
	file := x.pass.Fset.File(pos)
	if s := x.sources[file]; s != nil {
		return s, nil
	}
	if x.pass.code.cgo[file] {
		return nil, errors.New("golyze fixes no file that imports \"C\"")
	}
	text, err := x.pass.ReadFile(file.Name())
	if err != nil {
		return nil, err
	}
	if len(text) != file.Size() {
		return nil, fmt.Errorf("%s changed since it was read", file.Name())
	}
	s := &source{file: file, text: text}
	for _, f := range x.pass.code.files {
		if x.pass.Fset.File(f.Package) == file {
			for _, g := range f.Comments {
				s.comments = append(s.comments, g.List...)
			}
		}
	}
	x.sources[file] = s
	return s, nil
}

func (s *source) between(start, end token.Pos) string {
	return string(s.text[s.file.Offset(start):s.file.Offset(end)])
}

// inPlace returns code for the place of the node at, in parentheses where the
// code around it would take it apart otherwise, and its syntax.
func (x *replacer) inPlace(text string, at inspector.Cursor, src *source, expr bool) (string, ast.Node, error) {
	switch old := at.Node().(type) {
	case *ast.ImportSpec: // in a group, where the keyword of the fix cannot stand
		spec, isImport := strings.CutPrefix(text, "import")
		// Not at its end: the line break after a comment there keeps what
		// follows on the line out of the comment.
		spec = strings.TrimLeft(spec, " \t\r\n")
		f, err := parser.ParseFile(token.NewFileSet(), "", "package p\nimport (\n"+spec+"\n)", parser.SkipObjectResolution)
		if !isImport || err != nil {
			return "", nil, errors.New("the match is in a group of imports, and the fix is not one import that can stand there")
		}
		return spec, f, nil
	case ast.Decl:
		f, err := parser.ParseFile(token.NewFileSet(), "", "package p\n"+text, parser.SkipObjectResolution)
		if err != nil {
			return "", nil, fmt.Errorf("the result is not Go code: %w", err)
		}
		return text, f, nil
	case ast.Expr:
		if expr {
			e, err := parser.ParseExpr(text)
			if err != nil {
				return "", nil, fmt.Errorf("the result is not Go code: %w", err)
			}
			if !takes(at, e) {
				return "", nil, fmt.Errorf("%s cannot stand in the place of the match", describe(e))
			}
			if needsParens(at, e) {
				text = "(" + text + ")"
			}
			return joined(src.text[src.file.Offset(old.Pos())-1], text), e, nil
		}
		if at.ParentEdgeKind() != edge.ExprStmt_X {
			return "", nil, fmt.Errorf("the fix is statements, and the match is part of %s", describe(at.Parent().Node()))
		}
		at = at.Parent()
	case ast.Stmt:
	default:
		return "", nil, fmt.Errorf("%s cannot be replaced", describe(old))
	}
	list, err := parseStatements(text)
	if err != nil {
		return "", nil, err
	}
	if !takesStatements(at, list.List) {
		return "", nil, fmt.Errorf("the fix cannot stand in the place of the match in %s", describe(at.Parent().Node()))
	}
	return text, list, nil
}

func parseStatements(text string) (*ast.BlockStmt, error) {
	f, err := parser.ParseFile(token.NewFileSet(), "", "package p; func _() {\n"+text+"\n}", parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("the result is not Go code: %w", err)
	}
	if len(f.Decls) != 1 {
		return nil, errors.New("the result is not Go statements")
	}
	b := f.Decls[0].(*ast.FuncDecl).Body
	for _, s := range b.List {
		e, ok := s.(*ast.ExprStmt)
		if !ok {
			continue
		}
		if _, isCall := ast.Unparen(e.X).(*ast.CallExpr); !isCall && !isReceive(e.X) {
			return nil, fmt.Errorf("%s cannot stand as a statement", describe(e.X))
		}
	}
	return b, nil
}

// describe names a node in a message, such as "a BinaryExpr".
func describe(n ast.Node) string {
	name := reflect.TypeOf(n).Elem().Name()
	if strings.ContainsRune("AEIOU", rune(name[0])) {
		return "an " + name
	}
	return "a " + name
}

// takes reports whether n can stand at the place of the node at. The type of
// the field there says most of it: the name of a function is an identifier,
// and what defer runs is a call.
func takes(at inspector.Cursor, n ast.Node) bool {
	kind, i := at.ParentEdge()
	if kind == edge.Invalid {
		return true
	}
	switch n.(type) {
	case *ast.KeyValueExpr: // an ast.Expr, but only an element of a literal
		return kind == edge.CompositeLit_Elts
	case *ast.Ellipsis:
		return kind == edge.ArrayType_Len || kind == edge.Field_Type
	}
	t := kind.FieldType()
	if i >= 0 {
		t = t.Elem()
	}
	if !reflect.TypeOf(n).AssignableTo(t) {
		return false
	}
	for kind == edge.ParenExpr_X {
		at = at.Parent()
		kind = at.ParentEdgeKind()
	}
	switch kind {
	case edge.AssignStmt_Lhs, edge.IncDecStmt_X, edge.RangeStmt_Key, edge.RangeStmt_Value:
		return assignable(at.Parent().Node(), n)
	case edge.UnaryExpr_X:
		_, isLiteral := unparen(n).(*ast.CompositeLit)
		return at.Parent().Node().(*ast.UnaryExpr).Op != token.AND || isLiteral || assignable(nil, n)
	case edge.ExprStmt_X, edge.AssignStmt_Rhs:
		inSelect := at.Parent().ParentEdgeKind() == edge.CommClause_Comm
		_, isCall := unparen(n).(*ast.CallExpr)
		return isReceive(n) || !inSelect && (isCall || kind == edge.AssignStmt_Rhs)
	}
	return true
}

func unparen(n ast.Node) ast.Node {
	if e, ok := n.(ast.Expr); ok {
		return ast.Unparen(e)
	}
	return n
}

func isReceive(n ast.Node) bool {
	u, ok := unparen(n).(*ast.UnaryExpr)
	return ok && u.Op == token.ARROW
}

// assignable reports whether the statement by can assign to n. Without one, it
// reports whether n has an address.
func assignable(by, n ast.Node) bool {
	tok := token.ASSIGN
	switch by := by.(type) {
	case *ast.AssignStmt:
		tok = by.Tok
	case *ast.RangeStmt:
		tok = by.Tok
	}
	switch unparen(n).(type) {
	case *ast.Ident:
		return true
	case *ast.SelectorExpr, *ast.IndexExpr, *ast.StarExpr:
		return tok != token.DEFINE
	}
	return false
}

// inList reports whether the statement or declaration at is in a list of them.
// at may be the call that a statement consists of.
func inList(at inspector.Cursor) bool {
	if at.ParentEdgeKind() == edge.ExprStmt_X {
		at = at.Parent()
	}
	_, i := at.ParentEdge()
	return i >= 0
}

// takesStatements reports whether list can replace the statement at.
func takesStatements(at inspector.Cursor, list []ast.Stmt) bool {
	kind, i := at.ParentEdge()
	if i >= 0 {
		return true
	}
	if len(list) != 1 || !takes(at, list[0]) {
		return false
	}
	switch kind {
	case edge.CommClause_Comm:
		switch s := list[0].(type) {
		case *ast.SendStmt:
			return true
		case *ast.ExprStmt:
			return isReceive(s.X)
		case *ast.AssignStmt:
			return len(s.Rhs) == 1 && isReceive(s.Rhs[0])
		}
		return false
	case edge.LabeledStmt_Stmt:
		return true
	case edge.IfStmt_Else:
		switch list[0].(type) {
		case *ast.IfStmt, *ast.BlockStmt:
			return true
		}
		return false
	}
	switch list[0].(type) {
	case *ast.BlockStmt: // a body, which has a type of its own, or a statement of a list
		switch kind {
		case edge.IfStmt_Init, edge.ForStmt_Init, edge.ForStmt_Post, edge.SwitchStmt_Init, edge.TypeSwitchStmt_Init:
			return false
		}
		return true
	case *ast.ExprStmt, *ast.SendStmt, *ast.IncDecStmt, *ast.AssignStmt:
		return !inHeader(at) || !hasBareLiteral(list[0])
	}
	return false
}

// needsParens reports whether e has to be in parentheses to stay one operand
// at the place of the node at.
func needsParens(at inspector.Cursor, e ast.Expr) bool {
	kind := at.ParentEdgeKind()
	binary, isBinary := e.(*ast.BinaryExpr)
	switch kind {
	case edge.BinaryExpr_X, edge.BinaryExpr_Y:
		if isBinary {
			outer := at.Parent().Node().(*ast.BinaryExpr).Op.Precedence()
			if p := binary.Op.Precedence(); p < outer || p == outer && kind == edge.BinaryExpr_Y {
				return true
			}
		}
	case edge.UnaryExpr_X, edge.StarExpr_X:
		if isBinary {
			return true
		}
	case edge.SelectorExpr_X, edge.IndexExpr_X, edge.IndexListExpr_X, edge.SliceExpr_X, edge.TypeAssertExpr_X, edge.CallExpr_Fun:
		switch e := e.(type) {
		case *ast.BinaryExpr, *ast.UnaryExpr, *ast.StarExpr, *ast.ChanType:
			return true
		case *ast.BasicLit:
			return e.Kind == token.INT // 1.String is not a selector
		}
	case edge.ChanType_Value:
		if _, ok := e.(*ast.ChanType); ok {
			return true
		}
	}
	if endsConversion(at, e) {
		return true
	}
	return hasBareLiteral(e) && inHeader(at)
}

// endsConversion reports whether e, at the place of the node at, would take the
// parentheses of a conversion for its parameters or results, as func() does in
// []$t(x).
func endsConversion(at inspector.Cursor, e ast.Expr) bool {
	for ; endsInFunc(e); at = at.Parent() {
		switch at.ParentEdgeKind() {
		case edge.ArrayType_Elt, edge.MapType_Value, edge.ChanType_Value, edge.StarExpr_X, edge.Field_Type, edge.FieldList_List:
		case edge.FuncType_Results:
			if at.Node().(*ast.FieldList).Opening.IsValid() {
				return false
			}
		case edge.CallExpr_Fun:
			return true
		default:
			return false
		}
	}
	return false
}

// endsInFunc reports whether e is a type that ends with a function type, such
// as []func(). It would take parentheses after it for its results.
func endsInFunc(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.FuncType:
		return true
	case *ast.ArrayType:
		return endsInFunc(e.Elt)
	case *ast.MapType:
		return endsInFunc(e.Value)
	case *ast.ChanType:
		return endsInFunc(e.Value)
	case *ast.StarExpr:
		return endsInFunc(e.X)
	}
	return false
}

// inHeader reports whether the node at is where the parser takes a brace for
// the start of a body, as in the condition of an if statement.
func inHeader(at inspector.Cursor) bool {
	for ; ; at = at.Parent() {
		switch kind := at.ParentEdgeKind(); kind {
		case edge.IfStmt_Init, edge.IfStmt_Cond, edge.ForStmt_Init, edge.ForStmt_Cond, edge.ForStmt_Post,
			edge.SwitchStmt_Init, edge.SwitchStmt_Tag, edge.TypeSwitchStmt_Init, edge.TypeSwitchStmt_Assign,
			edge.RangeStmt_Key, edge.RangeStmt_Value, edge.RangeStmt_X:
			return true
		case edge.Invalid, edge.ParenExpr_X, edge.CallExpr_Args, edge.CompositeLit_Elts, edge.IndexExpr_Index, edge.IndexListExpr_Indices,
			edge.SliceExpr_Low, edge.SliceExpr_High, edge.SliceExpr_Max, edge.BlockStmt_List, edge.CaseClause_List, edge.CaseClause_Body, edge.CommClause_Body:
			return false
		}
	}
}

// hasBareLiteral reports whether n has a composite literal, such as T{}, whose
// brace is not between brackets and would start a body in a header.
func hasBareLiteral(n ast.Node) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		only := func(x ast.Expr) bool {
			found = found || hasBareLiteral(x)
			return false
		}
		switch n := n.(type) {
		case *ast.ParenExpr, *ast.FuncLit:
			return false
		case *ast.CompositeLit:
			switch n.Type.(type) {
			case *ast.ArrayType, *ast.MapType, *ast.StructType:
			default:
				found = true
			}
			return false
		case *ast.CallExpr:
			return only(n.Fun)
		case *ast.IndexExpr:
			return only(n.X)
		case *ast.IndexListExpr:
			return only(n.X)
		case *ast.SliceExpr:
			return only(n.X)
		}
		return !found
	})
	return found
}

// joined returns text for a place after the byte before, apart from it where
// the two would read as another token, as in a- and -b, or return and (b).
func joined(before byte, text string) string {
	const operators = "+-*/%&|^<>!"
	first, _ := utf8.DecodeRuneInString(text)
	word := func(r rune) bool { return r == '_' || r >= utf8.RuneSelf || unicode.IsLetter(r) || unicode.IsDigit(r) }
	if strings.IndexByte(operators, before) >= 0 && strings.ContainsRune(operators, first) || word(rune(before)) && word(first) {
		return " " + text
	}
	return text
}

// span is a part of a file.
type span struct{ start, end token.Pos }

// filling puts what the metavariables matched into the template of a fix.
type filling struct {
	*template
	src *source
	b   binding
	// start and end are those of the match.
	start, end token.Pos
	// kept are the parts of the match that the fix has.
	kept []span
	// statement: the fix is a metavariable alone, and it matched a statement
	// that is no expression, so the fix is that statement.
	statement bool
}

// fill returns the code of the fix, with the source text of what the
// metavariables matched.
func (f *filling) fill() (string, error) {
	if f.b.get(mismatch) != nil {
		return "", errors.New("the match differs from the pattern in a `...` or a `=` that the pattern does not compare")
	}
	spreads, err := f.spreads()
	if err != nil {
		return "", err
	}
	var out strings.Builder
	at := f.template.start
	for i, h := range f.holes {
		text, err := f.text(h, spreads)
		if err != nil {
			return "", err
		}
		start, end := h.start, h.end
		if f.isEmpty(h) {
			start, end = f.cut(i)
			start = max(start, at) // the line break may be gone already
		} else {
			text = trimBreak(joined(f.template.src[start-1], text), []byte(f.template.src[end:f.template.end]))
		}
		out.WriteString(f.template.src[at:start] + text)
		at = end
	}
	out.WriteString(f.template.src[at:f.template.end])
	return trimBreak(out.String(), f.src.text[f.src.file.Offset(f.end):]), nil
}

// spreads returns the arguments of the match that have a `...` where the
// pattern has none. Each has to be what a metavariable stands for, at each
// place of it, since the fix cannot say which place it means.
func (f *filling) spreads() ([]ast.Node, error) {
	var all []ast.Node
	for _, v := range f.b {
		if v.name == spreadArg {
			all = append(all, v.node)
		}
	}
	spread := func(v boundVar) bool {
		return slices.ContainsFunc(all, func(s ast.Node) bool { return holds(v.node, s) })
	}
	for _, s := range all {
		i := slices.IndexFunc(f.b, func(v boundVar) bool { return v.name != spreadArg && v.name != unnamed && holds(v.node, s) })
		if i < 0 {
			if slices.ContainsFunc(f.b, func(v boundVar) bool { return v.name == unnamed && holds(v.node, s) }) {
				continue // not in the fix, by the choice of its author
			}
			return nil, errors.New("the last argument of the match has a `...` that the pattern does not have")
		}
		name := strings.TrimPrefix(f.b[i].name, repeated)
		if slices.ContainsFunc(f.b, func(v boundVar) bool { return strings.TrimPrefix(v.name, repeated) == name && !spread(v) }) {
			return nil, fmt.Errorf("$%s is passed with a `...` at only some of its places", name)
		}
	}
	return all, nil
}

// trimBreak returns text without the line break after a comment at its end
// when the text that comes after it starts with one.
func trimBreak(text string, after []byte) string {
	if bytes.HasPrefix(bytes.TrimLeft(after, " \t\r"), []byte("\n")) {
		return strings.TrimSuffix(text, "\n")
	}
	return text
}

// text returns the source text of what a metavariable of the fix matched.
func (f *filling) text(h hole, spreads []ast.Node) (string, error) {
	n := f.b.get(h.name)
	nodes, isList := n.(listMatch)
	if !isList {
		nodes = listMatch{n}
	}
	if n == nil || isList != (h.use != oneNode) {
		return "", fmt.Errorf("$%s stands for something else in the match", h.name)
	}
	if len(nodes) == 0 {
		if call, ok := h.at.Parent().Node().(*ast.CallExpr); ok && call.Ellipsis.IsValid() && h.at.Node() == call.Args[len(call.Args)-1] {
			return "", fmt.Errorf("$*%s is empty, and the fix has a `...` after it", h.name)
		}
		return "", nil
	}
	for _, n := range nodes {
		var fits bool
		switch s, stmt := n.(ast.Stmt); {
		case !stmt:
			fits = takes(h.at, n)
		case f.expr && h.start == f.template.start && h.end == f.template.end:
			f.statement, fits = true, true
		case h.at.ParentEdgeKind() == edge.ExprStmt_X:
			fits = takesStatements(h.at.Parent(), []ast.Stmt{s})
		default:
			fits = takes(h.at, n)
		}
		if !fits {
			return "", fmt.Errorf("%s cannot stand in the place of $%s", describe(n), h.name)
		}
	}
	s := span{nodes[0].Pos(), nodes[len(nodes)-1].End()}
	after := ""
	if h.use == statements {
		s, after = f.withComments(s)
	}
	f.kept = append(f.kept, s)
	text := f.src.between(s.start, s.end) + after
	if e, ok := n.(ast.Expr); ok {
		if needsParens(h.at, e) {
			text = "(" + text + ")"
		}
	}
	if slices.ContainsFunc(spreads, func(s ast.Node) bool { return holds(n, s) }) {
		call, ok := h.at.Parent().Node().(*ast.CallExpr)
		if !ok || h.at.ParentEdgeIndex() != len(call.Args)-1 {
			return "", fmt.Errorf("$%s is passed with a `...`, which only the last argument can have", h.name)
		}
		if !call.Ellipsis.IsValid() {
			text += "..."
		}
	}
	return text, nil
}

// holds reports whether a metavariable that matched n has the node last, alone
// or at the end of a list.
func holds(n, last ast.Node) bool {
	if l, ok := n.(listMatch); ok {
		return len(l) > 0 && l[len(l)-1] == last
	}
	return n == last
}

// withComments adds to statements the comments right before and after them
// inside the match, and returns what has to follow them.
func (f *filling) withComments(s span) (span, string) {
	blank := func(start, end token.Pos) bool {
		return len(bytes.TrimSpace(f.src.text[f.src.file.Offset(start):f.src.file.Offset(end)])) == 0
	}
	after := ""
	for _, c := range f.src.comments {
		if s.end <= c.Pos() && c.End() <= f.end && blank(s.end, c.Pos()) {
			s.end, after = c.End(), ""
			if strings.HasPrefix(c.Text, "//") {
				after = "\n"
			}
		}
	}
	for _, c := range slices.Backward(f.src.comments) {
		if f.start <= c.Pos() && c.End() <= s.start && blank(c.End(), s.start) {
			s.start = c.Pos()
		}
	}
	return s, after
}

func (f *filling) isEmpty(h hole) bool {
	l, ok := f.b.get(h.name).(listMatch)
	return ok && len(l) == 0
}

// cut returns the part of the template to leave out for a hole without
// elements: it, and the comma that would be left over.
func (f *filling) cut(i int) (start, end int) {
	h := f.holes[i]
	if h.use == statements {
		// With its semicolon, or its line when nothing else is on it.
		before, after := strings.TrimRight(f.template.src[:h.start], " \t"), strings.TrimLeft(f.template.src[h.end:f.template.end], " \t")
		switch {
		case strings.HasPrefix(after, ";"):
			return h.start, f.template.end - len(after) + 1
		case !strings.HasSuffix(before, "\n"):
		case strings.HasPrefix(after, "\n"):
			return len(before), f.template.end - len(after) + 1
		case after == "":
			return len(before), h.end // the line break can end a comment
		}
		return h.start, h.end
	}
	offset := f.file.Offset
	kind := h.at.ParentEdgeKind()
	empty := func(c inspector.Cursor) bool {
		return slices.ContainsFunc(f.holes, func(o hole) bool { return o.at == c && f.isEmpty(o) })
	}
	prev, hasPrev := h.at.PrevSibling()
	hasPrev = hasPrev && prev.ParentEdgeKind() == kind
	for c, ok := prev, hasPrev; ok && c.ParentEdgeKind() == kind; c, ok = c.PrevSibling() {
		if !empty(c) {
			return offset(prev.Node().End()), h.end
		}
	}
	if next, ok := h.at.NextSibling(); ok && next.ParentEdgeKind() == kind {
		return h.start, offset(next.Node().Pos())
	}
	rest := f.template.src[h.end:]
	if trimmed := strings.TrimLeftFunc(rest, unicode.IsSpace); strings.HasPrefix(trimmed, ",") {
		return h.start, h.end + len(rest) - len(trimmed) + 1
	}
	return h.start, h.end
}

// The names under which mark binds what the matcher does not compare. No
// metavariable can have them.
const (
	spreadArg = "..." // an argument with a `...` that the pattern does not have
	mismatch  = "="   // any other difference
	repeated  = "+"   // before the name of a metavariable: another place of it
	unnamed   = "_"   // what a $_ or a $*_ matched
)

// mark notes where a match has a token that the pattern leaves out, or the
// other way round. The matcher goes by the positions of neither, but a fix
// made of the parts alone would change what the code means.
func (m *matcher) mark(p, n any) {
	note := func(name string, n ast.Node) { m.b = append(m.b, boundVar{name, n}) }
	switch p := p.(type) {
	case *ast.CallExpr:
		n := n.(*ast.CallExpr)
		if p.Ellipsis.IsValid() == n.Ellipsis.IsValid() {
			return
		}
		if len(p.Args) == 0 || p.Ellipsis.IsValid() {
			note(mismatch, n)
			return
		}
		note(spreadArg, n.Args[len(n.Args)-1])
	case *ast.TypeSpec:
		if p.Assign.IsValid() != n.(*ast.TypeSpec).Assign.IsValid() {
			note(mismatch, p)
		}
	}
}
