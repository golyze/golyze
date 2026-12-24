package linters

import (
	"cmp"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"net/textproto"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
	"golang.org/x/tools/go/types/typeutil"
)

const lateHeaderDoc = `Report a response header that is changed after it was sent.
net/http sends the headers with the status code, and ignores without an error
what a handler changes afterwards. Change the headers before WriteHeader and the
first write.

The rule follows the parameters of type http.ResponseWriter. It reports
Header().Set, Add and Del, an assignment to the header map and http.SetCookie
after WriteHeader, a write, a flush, http.Error, http.Redirect or the like, on
any path through the function. It does not follow helper functions.

It does not report trailers, changes after a 1xx status other than 101 or after
a write whose byte count is kept, changes where an encoder, a template, a
copy or a flush has failed, and test files. It does not follow a send into the next
iteration of a loop, and it skips functions with goto.

A function outside a test file whose ResponseWriter buffers the headers, such as
a test helper, gets a wrong finding.`

func lateHeaderCheck() *Check {
	a := &analysis.Analyzer{Name: "lateheader", Doc: lateHeaderDoc, Requires: []*analysis.Analyzer{inspect.Analyzer}, Run: runLateHeader}
	return &Check{Name: "late-header", Analyzer: a, Doc: firstLine(lateHeaderDoc), IgnoresGoMod: true}
}

func runLateHeader(pass *analysis.Pass) (any, error) {
	root := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector).Root()
	writers := map[*types.Var]bool{}
	for cur := range root.Preorder((*ast.FuncType)(nil)) {
		for _, field := range cur.Node().(*ast.FuncType).Params.List {
			for _, name := range field.Names {
				if v, ok := pass.TypesInfo.Defs[name].(*types.Var); ok && isResponseWriter(v.Type()) {
					writers[v] = true
				}
			}
		}
	}
	if len(writers) == 0 {
		return nil, nil
	}
	// A first pass over the whole package finds the declared trailers.
	trailers := map[string]bool{}
	for _, file := range pass.Files {
		for _, decl := range file.Decls {
			f := &headerFlow{pass: pass, writers: writers, trailers: trailers}
			f.findTrailers(decl)
		}
	}
	for _, file := range pass.Files {
		if strings.HasSuffix(pass.Fset.PositionFor(file.Pos(), false).Filename, "_test.go") {
			continue
		}
		for _, decl := range file.Decls {
			f := &headerFlow{pass: pass, writers: writers, trailers: trailers}
			f.aliases = f.findAliases(decl)
			f.findTrailers(decl)
			ast.Inspect(decl, func(n ast.Node) bool {
				var body *ast.BlockStmt
				switch n := n.(type) {
				case *ast.FuncDecl:
					body = n.Body
				case *ast.FuncLit:
					body = n.Body
				}
				// A closure may run at any time, so it starts with nothing sent.
				if body != nil && !hasGoto(body) {
					f.targets = nil
					f.list(body.List, headerState{})
				}
				return true
			})
		}
	}
	return nil, nil
}

func isResponseWriter(t types.Type) bool {
	return isNamed(t, "net/http", "ResponseWriter")
}

// send is a call that sends the headers.
type send struct {
	by  string
	pos token.Pos
	// err holds the error of a call that can fail before it writes anything.
	err *types.Var
}

// headerState is, for each ResponseWriter, the calls that may have sent its
// headers. A nil map is a place that does not run.
type headerState map[*types.Var][]send

func (s headerState) add(w *types.Var, by send) headerState {
	out := maps.Clone(s)
	out[w] = append(slices.Clip(out[w]), by)
	return out
}

func joinSent(states ...headerState) headerState {
	var out headerState
	for _, s := range states {
		if s == nil {
			continue
		}
		if out == nil {
			out = maps.Clone(s)
			continue
		}
		for w, sends := range s {
			for _, by := range sends {
				if !slices.Contains(out[w], by) {
					out[w] = append(slices.Clip(out[w]), by)
				}
			}
		}
	}
	return out
}

// without drops the calls that may have written nothing where the condition
// that is checked holds.
func (s headerState) without(drop func(send) bool) headerState {
	if s == nil {
		return nil
	}
	out := maps.Clone(s)
	for w, sends := range out {
		out[w] = slices.DeleteFunc(slices.Clone(sends), drop)
	}
	return out
}

// headerAlias is a variable that stands for something of a ResponseWriter.
type headerAlias struct {
	writer *types.Var
	kind   aliasKind
}

type aliasKind int

const (
	aliasHeader     aliasKind = iota + 1 // w.Header()
	aliasEncoder                         // json.NewEncoder(w)
	aliasFlusher                         // w.(http.Flusher)
	aliasController                      // http.NewResponseController(w)
)

type headerFlow struct {
	pass    *analysis.Pass
	writers map[*types.Var]bool
	aliases map[*types.Var]headerAlias
	// trailers are the constant names declared anywhere in the package, in
	// canonical form, so that a helper can declare them. Of the declaration:
	// declares, a trailer; unknown, one by a name that is not constant;
	// prefixed, http.TrailerPrefix used.
	trailers                    map[string]bool
	declares, unknown, prefixed bool
	targets                     []*sentTarget
}

// sentTarget is a statement that a break or a continue can leave.
type sentTarget struct {
	label             string
	loop              bool
	breaks, continues headerState
}

func (f *headerFlow) writer(e ast.Expr) *types.Var {
	id, ok := ast.Unparen(e).(*ast.Ident)
	if !ok {
		return nil
	}
	if v, ok := f.pass.TypesInfo.Uses[id].(*types.Var); ok && f.writers[v] {
		return v
	}
	return nil
}

func (f *headerFlow) variable(e ast.Expr) *types.Var {
	id, ok := ast.Unparen(e).(*ast.Ident)
	if !ok {
		return nil
	}
	v, _ := f.pass.TypesInfo.ObjectOf(id).(*types.Var)
	return v
}

// resolve returns the writer that e, of the kind k, belongs to.
func (f *headerFlow) resolve(e ast.Expr, k aliasKind) *types.Var {
	if a, ok := f.aliases[f.variable(e)]; ok && a.kind == k {
		return a.writer
	}
	if a, ok := f.derived(e); ok && a.kind == k {
		return a.writer
	}
	return nil
}

// derived reads an expression that makes something of a writer.
func (f *headerFlow) derived(e ast.Expr) (headerAlias, bool) {
	var out headerAlias
	switch e := ast.Unparen(e).(type) {
	case *ast.TypeAssertExpr:
		if e.Type != nil && isNamed(f.pass.TypesInfo.TypeOf(e.Type), "net/http", "Flusher") {
			out = headerAlias{f.writer(e.X), aliasFlusher}
		}
	case *ast.CallExpr:
		fn, ok := typeutil.Callee(f.pass.TypesInfo, e).(*types.Func)
		if !ok || fn.Pkg() == nil {
			return out, false
		}
		switch path, name := fn.Pkg().Path(), fn.Name(); {
		case name == "Header" && len(e.Args) == 0:
			if sel, ok := ast.Unparen(e.Fun).(*ast.SelectorExpr); ok {
				out = headerAlias{f.writer(sel.X), aliasHeader}
			}
		case len(e.Args) != 1:
		case name == "NewEncoder" && (path == "encoding/json" || path == "encoding/xml"):
			out = headerAlias{f.writer(e.Args[0]), aliasEncoder}
		case name == "NewResponseController" && path == "net/http":
			out = headerAlias{f.writer(e.Args[0]), aliasController}
		}
	}
	return out, out.writer != nil
}

// findAliases returns the variables that get one value, made of a writer.
func (f *headerFlow) findAliases(root ast.Node) map[*types.Var]headerAlias {
	out := map[*types.Var]headerAlias{}
	values := map[*types.Var]int{}
	bind := func(lhs ast.Expr, rhs ast.Expr) {
		v := f.variable(lhs)
		if v == nil {
			return
		}
		values[v]++
		if a, ok := f.derived(rhs); ok {
			out[v] = a
		}
	}
	ast.Inspect(root, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			for i, l := range n.Lhs {
				switch {
				case len(n.Lhs) == len(n.Rhs):
					bind(l, n.Rhs[i])
				case i == 0:
					bind(l, n.Rhs[0])
				default:
					bind(l, nil)
				}
			}
		case *ast.ValueSpec:
			for i, name := range n.Names {
				if i < len(n.Values) {
					bind(name, n.Values[i])
				}
			}
		}
		return true
	})
	maps.DeleteFunc(out, func(v *types.Var, _ headerAlias) bool { return values[v] > 1 })
	return out
}

func (f *headerFlow) constant(e ast.Expr) (string, bool) {
	v := f.pass.TypesInfo.Types[e].Value
	if v == nil || v.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(v), true
}

// headerEntry reads m[key] of a header map of a writer.
func (f *headerFlow) headerEntry(e ast.Expr) (w *types.Var, key ast.Expr) {
	if i, ok := ast.Unparen(e).(*ast.IndexExpr); ok {
		return f.resolve(i.X, aliasHeader), i.Index
	}
	return nil, nil
}

// headerCall reads a call of a method of a header map of a writer.
func (f *headerFlow) headerCall(call *ast.CallExpr) (w *types.Var, method string) {
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || len(call.Args) == 0 {
		return nil, ""
	}
	return f.resolve(sel.X, aliasHeader), sel.Sel.Name
}

func (f *headerFlow) declare(values []ast.Expr) {
	f.declares = true
	for _, v := range values {
		names, ok := f.constant(v)
		if !ok {
			f.unknown = true
			continue
		}
		for name := range strings.SplitSeq(names, ",") {
			f.trailers[textproto.CanonicalMIMEHeaderKey(strings.TrimSpace(name))] = true
		}
	}
}

func (f *headerFlow) findTrailers(root ast.Node) {
	isTrailer := func(key ast.Expr) bool {
		s, ok := f.constant(key)
		return ok && textproto.CanonicalMIMEHeaderKey(s) == "Trailer"
	}
	// Any header counts, so that a helper that gets only the map declares too.
	isHeader := func(e ast.Expr) bool { return isNamed(f.pass.TypesInfo.TypeOf(e), "net/http", "Header") }
	ast.Inspect(root, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			sel, ok := ast.Unparen(n.Fun).(*ast.SelectorExpr)
			if ok && len(n.Args) == 2 && (sel.Sel.Name == "Set" || sel.Sel.Name == "Add") && isHeader(sel.X) && isTrailer(n.Args[0]) {
				f.declare(n.Args[1:])
			}
		case *ast.AssignStmt:
			for i, l := range n.Lhs {
				if x, ok := ast.Unparen(l).(*ast.IndexExpr); ok && isHeader(x.X) && isTrailer(x.Index) {
					lit, ok := ast.Unparen(n.Rhs[min(i, len(n.Rhs)-1)]).(*ast.CompositeLit)
					if !ok {
						f.declares, f.unknown = true, true
						continue
					}
					f.declare(lit.Elts)
				}
			}
		case *ast.SelectorExpr:
			if o := f.pass.TypesInfo.Uses[n.Sel]; o != nil && o.Name() == "TrailerPrefix" && o.Pkg() != nil && o.Pkg().Path() == "net/http" {
				f.prefixed = true
			}
		}
		return true
	})
}

// startsTrailer reports whether a concatenation begins as a trailer's key.
func (f *headerFlow) startsTrailer(key ast.Expr) bool {
	for {
		b, ok := ast.Unparen(key).(*ast.BinaryExpr)
		if !ok {
			s, ok := f.constant(key)
			return ok && strings.HasPrefix(s, "Trailer:")
		}
		key = b.X
	}
}

// late reports a change of a header of w where it was sent. key is nil for a
// change that no trailer can be.
func (f *headerFlow) late(at ast.Node, w *types.Var, key ast.Expr, what string, s headerState) {
	if len(s[w]) == 0 || key != nil && f.unknown {
		return
	}
	if key != nil {
		name, ok := f.constant(key)
		if !ok {
			if f.prefixed || f.declares {
				return
			}
			if f.startsTrailer(key) {
				return
			}
			what = "this change of the headers"
		} else {
			if strings.HasPrefix(name, "Trailer:") || f.trailers[textproto.CanonicalMIMEHeaderKey(name)] {
				return
			}
			what = "this change of " + name
		}
	}
	first := slices.MinFunc(s[w], func(a, b send) int { return int(a.pos - b.pos) })
	f.pass.Report(analysis.Diagnostic{Pos: at.Pos(), End: at.End(),
		Message: first.by + " sends the headers before this, so net/http ignores " + what})
}

// call reports a late change and records a send. discarded: the call is a
// statement whose first result nothing keeps. err takes its error.
func (f *headerFlow) call(call *ast.CallExpr, s headerState, discarded bool, err *types.Var) headerState {
	if w, method := f.headerCall(call); w != nil {
		if method == "Set" || method == "Add" || method == "Del" {
			f.late(call, w, call.Args[0], "", s)
		}
		return s
	}
	fn, ok := typeutil.Callee(f.pass.TypesInfo, call).(*types.Func)
	if !ok || fn.Pkg() == nil {
		return s
	}
	path, name := fn.Pkg().Path(), fn.Name()
	sent := func(w *types.Var, by string, err *types.Var) headerState {
		if w == nil {
			return s
		}
		return s.add(w, send{by: by, pos: call.Pos(), err: err})
	}
	var first *types.Var
	if len(call.Args) > 0 {
		first = f.writer(call.Args[0])
	}
	if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok && fn.Signature().Recv() != nil {
		switch w := f.writer(sel.X); {
		case w != nil && name == "WriteHeader" && len(call.Args) == 1:
			if !f.informational(call.Args[0]) {
				return sent(w, "WriteHeader", nil)
			}
		case w != nil && name == "Write" && discarded:
			return sent(w, "Write", nil)
		case name == "Flush":
			return sent(cmp.Or(f.resolve(sel.X, aliasFlusher), f.resolve(sel.X, aliasController)), "Flush", err)
		case name == "Encode":
			return sent(f.resolve(sel.X, aliasEncoder), "Encode", err)
		case (name == "Execute" || name == "ExecuteTemplate") && (path == "text/template" || path == "html/template"):
			return sent(first, name, err)
		}
		return s
	}
	switch {
	case path == "net/http" && name == "SetCookie" && first != nil:
		f.late(call, first, nil, "this cookie", s)
	case path == "net/http" && slices.Contains([]string{"Error", "NotFound", "Redirect", "ServeContent", "ServeFile", "ServeFileFS"}, name):
		return sent(first, "http."+name, nil)
	case !discarded:
	case path == "fmt" && strings.HasPrefix(name, "Fprint"):
		return sent(first, "fmt."+name, nil)
	case path == "io" && name == "WriteString":
		return sent(first, "io."+name, nil)
	case path == "io" && strings.HasPrefix(name, "Copy"):
		return sent(first, "io."+name, err)
	}
	return s
}

// informational reports whether a status code is one that leaves the headers
// open for the final one.
func (f *headerFlow) informational(code ast.Expr) bool {
	v := f.pass.TypesInfo.Types[code].Value
	if v == nil {
		return false
	}
	n, ok := constant.Int64Val(v)
	return ok && n >= 100 && n < 200 && n != 101
}

// expr follows the calls of an expression in the order they run. top is the
// call whose result the statement discards, and err takes the error of result.
func (f *headerFlow) expr(e ast.Node, s headerState, top, result ast.Expr, err *types.Var) headerState {
	if s == nil || e == nil {
		return s
	}
	var stack []ast.Node
	ast.Inspect(e, func(n ast.Node) bool {
		if n == nil {
			if call, ok := stack[len(stack)-1].(*ast.CallExpr); ok {
				var callErr *types.Var
				if result != nil && ast.Unparen(result) == call {
					callErr = err
				}
				s = f.call(call, s, top != nil && ast.Unparen(top) == call, callErr)
			}
			stack = stack[:len(stack)-1]
			return true
		}
		if _, ok := n.(*ast.FuncLit); ok {
			return false
		}
		stack = append(stack, n)
		return true
	})
	return s
}

func (f *headerFlow) assign(n *ast.AssignStmt, s headerState) headerState {
	var top, result ast.Expr
	var err *types.Var
	if len(n.Rhs) == 1 {
		result = n.Rhs[0]
		err = f.variable(n.Lhs[len(n.Lhs)-1])
		if id, ok := n.Lhs[0].(*ast.Ident); ok && id.Name == "_" {
			top = n.Rhs[0]
		}
	}
	// What the variables held before says nothing about their new values.
	for _, l := range n.Lhs {
		if v := f.variable(l); v != nil {
			for w, sends := range s {
				if slices.ContainsFunc(sends, func(by send) bool { return by.err == v }) {
					out := slices.Clone(sends)
					for i := range out {
						if out[i].err == v {
							out[i].err = nil
						}
					}
					s = maps.Clone(s)
					s[w] = out
				}
			}
		}
	}
	for _, r := range n.Rhs {
		s = f.expr(r, s, top, result, err)
	}
	for _, l := range n.Lhs {
		if w, key := f.headerEntry(l); w != nil {
			f.late(l, w, key, "", s)
			continue
		}
		if w := f.writer(l); w != nil {
			s = maps.Clone(s)
			delete(s, w)
		}
	}
	return s
}

// cond returns what holds where the condition is true and where it is false.
func (f *headerFlow) cond(e ast.Expr, s headerState) (yes, no headerState) {
	switch e := ast.Unparen(e).(type) {
	case *ast.UnaryExpr:
		if e.Op == token.NOT {
			yes, no = f.cond(e.X, s)
			return no, yes
		}
	case *ast.BinaryExpr:
		switch e.Op {
		case token.LAND:
			xYes, xNo := f.cond(e.X, s)
			yes, no = f.cond(e.Y, xYes)
			return yes, joinSent(xNo, no)
		case token.LOR:
			xYes, xNo := f.cond(e.X, s)
			yes, no = f.cond(e.Y, xNo)
			return joinSent(xYes, yes), no
		case token.EQL, token.NEQ:
			x, other := e.X, e.Y
			if f.isNil(x) {
				x, other = other, x
			}
			s = f.expr(other, f.expr(x, s, nil, nil, nil), nil, nil, nil)
			failed := f.failed(x, s)
			// A sentinel can stand on either side.
			if !f.isNil(other) {
				failed = f.failed(other, failed)
			}
			switch {
			// Equal to nil, the call succeeded; equal to another error, it failed.
			case f.isNil(other) && e.Op == token.EQL:
				return s, failed
			case f.isNil(other):
				return failed, s
			case !isError(f.pass.TypesInfo.TypeOf(other)):
				return s, s
			case e.Op == token.EQL:
				return failed, s
			}
			return s, failed
		}
	case *ast.CallExpr:
		fn, ok := typeutil.Callee(f.pass.TypesInfo, e).(*types.Func)
		if ok && fn.Pkg() != nil && fn.Pkg().Path() == "errors" && (fn.Name() == "Is" || fn.Name() == "As") && len(e.Args) == 2 {
			s = f.expr(e, s, nil, nil, nil)
			return f.failed(e.Args[0], s), s
		}
	}
	s = f.expr(e, s, nil, nil, nil)
	return s, s
}

func (f *headerFlow) isNil(e ast.Expr) bool { return f.pass.TypesInfo.Types[e].IsNil() }

func isError(t types.Type) bool { return t != nil && types.Implements(t, errorInterface) }

// failed returns what holds where the error e is not nil. e can be the call
// itself, as in "enc.Encode(v) != nil".
func (f *headerFlow) failed(e ast.Expr, s headerState) headerState {
	call, ok := ast.Unparen(e).(*ast.CallExpr)
	if !ok {
		return s.without(func(by send) bool { v := f.variable(e); return v != nil && by.err == v })
	}
	return s.without(func(by send) bool {
		return by.pos == call.Pos() && (by.by == "Encode" || by.by == "Execute" || by.by == "ExecuteTemplate" || by.by == "Flush")
	})
}

func (f *headerFlow) list(list []ast.Stmt, s headerState) headerState {
	for _, stmt := range list {
		s = f.stmt(stmt, s, "")
	}
	return s
}

// stmt returns what holds after a statement that runs where s holds. label is
// that of the statement. Deferred calls and goroutines do not run here.
func (f *headerFlow) stmt(stmt ast.Stmt, s headerState, label string) headerState {
	if s == nil || stmt == nil {
		return s
	}
	switch n := stmt.(type) {
	case *ast.BlockStmt:
		return f.list(n.List, s)
	case *ast.LabeledStmt:
		return f.stmt(n.Stmt, s, n.Label.Name)
	case *ast.DeferStmt, *ast.GoStmt:
	case *ast.ExprStmt:
		s = f.expr(n.X, s, n.X, nil, nil)
		if call, ok := ast.Unparen(n.X).(*ast.CallExpr); ok && noReturn(f.pass.TypesInfo, call) {
			return nil
		}
	case *ast.AssignStmt:
		return f.assign(n, s)
	case *ast.DeclStmt:
		d, ok := n.Decl.(*ast.GenDecl)
		if !ok || d.Tok != token.VAR {
			return s
		}
		for _, spec := range d.Specs {
			if v := spec.(*ast.ValueSpec); len(v.Values) > 0 {
				lhs := make([]ast.Expr, len(v.Names))
				for i, name := range v.Names {
					lhs[i] = name
				}
				s = f.assign(&ast.AssignStmt{Lhs: lhs, Rhs: v.Values}, s)
			}
		}
	case *ast.IfStmt:
		yes, no := f.cond(n.Cond, f.stmt(n.Init, s, ""))
		if n.Else != nil {
			no = f.stmt(n.Else, no, "")
		}
		return joinSent(f.stmt(n.Body, yes, ""), no)
	case *ast.ReturnStmt:
		f.expr(n, s, nil, nil, nil)
		return nil
	case *ast.BranchStmt:
		if n.Tok == token.FALLTHROUGH {
			return s
		}
		for _, t := range slices.Backward(f.targets) {
			if n.Label != nil && n.Label.Name != t.label || n.Tok == token.CONTINUE && !t.loop {
				continue
			}
			if n.Tok == token.BREAK {
				t.breaks = joinSent(t.breaks, s)
			} else {
				t.continues = joinSent(t.continues, s)
			}
			break
		}
		return nil
	case *ast.ForStmt:
		s = f.stmt(n.Init, s, "")
		var exit headerState // without a condition, only a break leaves
		if n.Cond != nil {
			s, exit = f.cond(n.Cond, s)
		}
		return f.loop(n.Body, n.Post, s, exit, label)
	case *ast.RangeStmt:
		s = f.expr(n.X, s, nil, nil, nil)
		return f.loop(n.Body, nil, s, s, label)
	case *ast.SwitchStmt:
		s = f.expr(n.Tag, f.stmt(n.Init, s, ""), nil, nil, nil)
		return f.clauses(n.Body, s, label, n.Tag == nil, n.Tag)
	case *ast.TypeSwitchStmt:
		s = f.stmt(n.Assign, f.stmt(n.Init, s, ""), "")
		return f.clauses(n.Body, s, label, false, asserted(n.Assign))
	case *ast.SelectStmt:
		return f.clauses(n.Body, s, label, false, nil)
	default:
		return f.expr(n, s, nil, nil, nil)
	}
	return s
}

// loop follows a body once. A send of one iteration does not reach the next,
// since a flag often keeps the headers from being set twice; it does reach what
// comes after the loop.
func (f *headerFlow) loop(body *ast.BlockStmt, post ast.Stmt, entry, exit headerState, label string) headerState {
	t := &sentTarget{label: label, loop: true}
	f.targets = append(f.targets, t)
	end := f.stmt(body, entry, "")
	end = f.stmt(post, joinSent(end, t.continues), "")
	f.targets = f.targets[:len(f.targets)-1]
	out := joinSent(exit, t.breaks)
	if out == nil {
		return nil
	}
	return joinSent(out, end)
}

// clauses follows the cases of a switch or a select. tagless: the cases are
// conditions. tag is what the others switch over.
func (f *headerFlow) clauses(body *ast.BlockStmt, s headerState, label string, tagless bool, tag ast.Expr) headerState {
	if s == nil {
		return nil
	}
	t := &sentTarget{label: label}
	f.targets = append(f.targets, t)
	var out, fallen headerState
	// A select always runs one of its cases, a switch only with a default.
	passes := true
	// A default runs when no case matches, wherever it stands.
	rest := s
	overError := tag != nil && isError(f.pass.TypesInfo.TypeOf(tag))
	matched := map[ast.Stmt]headerState{}
	for _, stmt := range body.List {
		if c, ok := stmt.(*ast.CaseClause); ok {
			for _, e := range c.List {
				var yes headerState
				switch {
				case tagless:
					yes, rest = f.cond(e, rest)
				case overError && f.isNil(e):
					yes, rest = rest, f.failed(tag, rest)
				case overError:
					rest = f.expr(e, rest, nil, nil, nil)
					yes = f.failed(tag, rest)
				default:
					rest = f.expr(e, rest, nil, nil, nil)
					yes = rest
				}
				matched[c] = joinSent(matched[c], yes)
			}
		}
	}
	for _, stmt := range body.List {
		var list []ast.Stmt
		var entry headerState
		switch c := stmt.(type) {
		case *ast.CaseClause:
			list = c.Body
			passes = passes && c.List != nil
			entry = matched[c]
			if c.List == nil {
				entry = rest
			}
		case *ast.CommClause:
			list = c.Body
			passes = false
			entry = f.stmt(c.Comm, s, "")
		}
		end := f.list(list, joinSent(entry, fallen))
		fallen = nil
		if n := len(list) - 1; n >= 0 && isFallthrough(list[n]) {
			fallen = end
		} else {
			out = joinSent(out, end)
		}
	}
	f.targets = f.targets[:len(f.targets)-1]
	if passes {
		out = joinSent(out, rest)
	}
	return joinSent(out, t.breaks)
}

// asserted returns x of the x.(type) of a type switch.
func asserted(s ast.Stmt) ast.Expr {
	var e ast.Expr
	switch s := s.(type) {
	case *ast.ExprStmt:
		e = s.X
	case *ast.AssignStmt:
		e = s.Rhs[0]
	}
	if a, ok := ast.Unparen(e).(*ast.TypeAssertExpr); ok {
		return a.X
	}
	return nil
}

func isNamed(t types.Type, path, name string) bool {
	n, ok := types.Unalias(t).(*types.Named)
	return ok && n.Obj().Name() == name && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == path
}
