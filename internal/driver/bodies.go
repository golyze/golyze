package driver

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/load"
)

// bodySyntax finds, before any type check, the functions of a package that a
// fact of a depSkip analyzer can be about, or that such a function needs. The
// tests err on the side of keeping a body: one kept for nothing costs time,
// and one dropped by mistake loses a finding (TestTrimmedFacts).
type bodySyntax struct {
	files []*ast.File
	// imports has the packages a file imports by the name it uses for them, and
	// dot the files that import one with a dot.
	imports map[*ast.File]map[string]*load.Package
	dot     map[*ast.File]bool
	types   map[string]ast.Expr
	// never has the names of the functions and methods that may never return.
	never map[string]bool
	// methods has the names of each type's methods.
	methods map[string]map[string]bool
	// seesOthers: the package imports one that is not of the standard library, so that
	// a method it calls can be of a type there.
	seesOthers bool
	// byName: ctrlflow knows functions of this package by their names.
	byName bool
	// apart finds out about other functions than the one that is read, where files
	// have no functions: whether one of that name in the package may never return, or,
	// with dep, that function of another package.
	apart func(dep *load.Package, name string) bool
}

// neverReturns reports whether a function or method of the package that is called name
// may never return.
func (s *bodySyntax) neverReturns(name string) bool {
	if s.apart != nil {
		return s.apart(nil, name)
	}
	return s.never[name]
}

func (s *bodySyntax) importNeverReturns(dep *load.Package, name string) bool {
	switch {
	case dep.Standard:
		return stdNeverReturns[dep.PkgPath+"."+name]
	case s.apart != nil:
		return s.apart(dep, name)
	}
	return true
}

// stdNeverReturns has the functions of the standard library that never return,
// stdNeverMethods the names of such methods, and stdEven the functions that
// need an even number of elements (TestStdFactNames).
var stdNeverReturns = map[string]bool{
	"log.Fatal": true, "log.Fatalf": true, "log.Fatalln": true,
	"log.Panic": true, "log.Panicf": true, "log.Panicln": true,
	"os.Exit": true, "runtime.CPUProfile": true, "runtime.Goexit": true, "syscall.Exit": true, "testing.Main": true,
}

var stdNeverMethods = map[string]bool{
	"Fatal": true, "Fatalf": true, "Fatalln": true, "Panic": true, "Panicf": true, "Panicln": true,
	"FailNow": true, "Skip": true, "Skipf": true, "SkipNow": true,
	"String": true,
}

var stdEven = map[string]bool{"runtime/pprof.Labels": true, "strings.NewReplacer": true}

// neverByName has the packages of which ctrlflow knows functions that never
// return by their names.
var neverByName = map[string]bool{
	"go.uber.org/zap": true, "github.com/sirupsen/logrus": true, "k8s.io/klog": true, "k8s.io/klog/v2": true,
}

func inMainModule(p *load.Package) bool {
	return p != nil && !p.Standard && p.Module != nil && p.Module.Main
}

// newBodySyntax reads the declarations of files, which belong to p.
func newBodySyntax(p *load.Package, files []*ast.File) *bodySyntax {
	s := &bodySyntax{
		files:   files,
		imports: map[*ast.File]map[string]*load.Package{},
		dot:     map[*ast.File]bool{},
		types:   map[string]ast.Expr{},
		methods: map[string]map[string]bool{},
		byName:  neverByName[p.PkgPath],
		// The types of a variable or field are often imported in another file than calls
		// its methods, and files can be one of the package alone.
		seesOthers: slices.ContainsFunc(p.Imports, func(dep *load.Package) bool { return !dep.Standard }),
	}
	for _, f := range files {
		names := map[string]*load.Package{}
		s.imports[f] = names
		for _, spec := range f.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}
			dep := p.Import(path)
			if dep == nil {
				continue
			}
			switch {
			case spec.Name == nil:
				names[p.Stated(path).Name] = dep
			case spec.Name.Name == ".":
				s.dot[f] = true
			default:
				names[spec.Name.Name] = dep
			}
		}
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if ts, ok := spec.(*ast.TypeSpec); ok {
						s.types[ts.Name.Name] = ts.Type
					}
				}
			case *ast.FuncDecl:
				if t := receiverType(d); t != "" {
					if s.methods[t] == nil {
						s.methods[t] = map[string]bool{}
					}
					s.methods[t][d.Name.Name] = true
				}
			}
		}
	}
	return s
}

// receiverType is the name of the type fd is a method of, or "".
func receiverType(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return ""
	}
	t := fd.Recv.List[0].Type
	for {
		switch u := t.(type) {
		case *ast.StarExpr:
			t = u.X
		case *ast.ParenExpr:
			t = u.X
		case *ast.IndexExpr:
			t = u.X
		case *ast.IndexListExpr:
			t = u.X
		case *ast.Ident:
			return u.Name
		default:
			return ""
		}
	}
}

// function is one declared function with a body, and its file.
type function struct {
	decl *ast.FuncDecl
	file *ast.File
	// local has the names declared in it, found when first asked for: several analyzers
	// can ask about a function of another module at once.
	local map[string]bool
	once  sync.Once
}

func (f *function) declares(name string) bool {
	f.once.Do(func() {
		f.local = map[string]bool{}
		add := func(ids ...*ast.Ident) {
			for _, id := range ids {
				f.local[id.Name] = true
			}
		}
		ast.Inspect(f.decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.Field:
				add(n.Names...)
			case *ast.ValueSpec:
				add(n.Names...)
			case *ast.RangeStmt:
				for _, e := range []ast.Expr{n.Key, n.Value} {
					if id, ok := e.(*ast.Ident); ok {
						add(id)
					}
				}
			case *ast.AssignStmt:
				if n.Tok == token.DEFINE {
					for _, e := range n.Lhs {
						if id, ok := e.(*ast.Ident); ok {
							add(id)
						}
					}
				}
			}
			return true
		})
	})
	return f.local[name]
}

// functions lists the declared functions that have a body, once never is known.
func (s *bodySyntax) functions() (funcs []*function) {
	for _, f := range s.files {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
				funcs = append(funcs, &function{decl: fd, file: f})
			}
		}
	}
	if s.never == nil {
		s.findNever(funcs)
	}
	return funcs
}

// trim drops the bodies that no fact can come from, or with printf none of
// printf's, and reports whether anything is left that one can come from.
func (s *bodySyntax) trim(printf bool) bool {
	funcs := s.functions()
	// A method of an interface is a printf wrapper when what implements it is,
	// which any expression of the package can show.
	all := s.printsThroughInterface()
	candidates := map[string][]*ast.FuncDecl{}
	keep := map[*ast.FuncDecl]bool{}
	var queue []ast.Node
	take := func(fd *ast.FuncDecl) {
		if !keep[fd] {
			keep[fd] = true
			queue = append(queue, fd.Body)
		}
	}
	for _, f := range funcs {
		fd := f.decl
		switch {
		case all || assignsPrinter(fd.Body):
			// The fact is about the variable or field, whatever function sets it.
			take(fd)
		case printsArguments(fd) || !printf && (s.checksEven(f) || s.mayBePure(fd) || s.mayNotBeNil(f) || !s.returns(f)):
			// Importers can name an exported one only.
			candidates[fd.Name.Name] = append(candidates[fd.Name.Name], fd)
			if fd.Name.IsExported() {
				take(fd)
			}
		}
	}
	found := len(queue) > 0
	for _, f := range s.files {
		for _, d := range f.Decls {
			if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == token.VAR && assignsPrinter(gd) {
				found = true
				queue = append(queue, gd)
			}
		}
	}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		ast.Inspect(n, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				for _, fd := range candidates[id.Name] {
					take(fd)
				}
			}
			return true
		})
	}
	for _, f := range funcs {
		if !keep[f.decl] {
			f.decl.Body = nil
		}
	}
	return found
}

func (s *bodySyntax) printsThroughInterface() (yes bool) {
	for _, f := range s.files {
		ast.Inspect(f, func(n ast.Node) bool {
			if it, ok := n.(*ast.InterfaceType); ok {
				for _, m := range it.Methods.List {
					if ft, ok := m.Type.(*ast.FuncType); ok && printArguments(ft) != "" {
						yes = true
					}
				}
			}
			return !yes
		})
	}
	return yes
}

var basicTypes = map[string]bool{
	"bool": true, "string": true, "byte": true, "rune": true, "uintptr": true,
	"int": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true,
	"float32": true, "float64": true, "complex64": true, "complex128": true,
}

// printArguments is the name of the last parameter of ft when it may be an
// ...any, or "_" for one without a name.
func printArguments(ft *ast.FuncType) string {
	if ft.Params == nil || len(ft.Params.List) == 0 {
		return ""
	}
	last := ft.Params.List[len(ft.Params.List)-1]
	variadic, ok := last.Type.(*ast.Ellipsis)
	if !ok {
		return ""
	}
	switch t := variadic.Elt.(type) {
	case *ast.Ident:
		if basicTypes[t.Name] || t.Name == "error" {
			return ""
		}
	case *ast.StarExpr, *ast.ArrayType, *ast.MapType, *ast.ChanType, *ast.FuncType, *ast.StructType:
		return ""
	}
	if len(last.Names) == 0 {
		return "_"
	}
	return last.Names[len(last.Names)-1].Name
}

// forwards reports whether body passes name on as the last argument of a call.
func forwards(body *ast.BlockStmt, name string) (yes bool) {
	ast.Inspect(body, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok && len(c.Args) > 0 {
			id, ok := c.Args[len(c.Args)-1].(*ast.Ident)
			yes = yes || ok && id.Name == name
		}
		return !yes
	})
	return yes
}

// printsArguments reports whether fd may be a printf wrapper.
func printsArguments(fd *ast.FuncDecl) bool {
	name := printArguments(fd.Type)
	return name != "" && forwards(fd.Body, name)
}

// assignsPrinter reports whether in gives a variable or field a function that
// may be a printf wrapper.
func assignsPrinter(in ast.Node) (yes bool) {
	check := func(values []ast.Expr) {
		for _, v := range values {
			if fl, ok := v.(*ast.FuncLit); ok {
				name := printArguments(fl.Type)
				yes = yes || name != "" && forwards(fl.Body, name)
			}
		}
	}
	ast.Inspect(in, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			if n.Tok == token.ASSIGN {
				check(n.Rhs)
			}
		case *ast.ValueSpec:
			check(n.Values)
		}
		return !yes
	})
	return yes
}

// checksEven reports whether SA5012 may find that a parameter of f needs an
// even number of elements: f computes a remainder, or passes the parameter to
// a function that may. The slice types of the standard library do not hold
// pairs.
func (s *bodySyntax) checksEven(f *function) (yes bool) {
	slicesOf := map[string]bool{}
	for _, p := range f.decl.Type.Params.List {
		if s.mayBeSlice(f.file, p.Type) {
			for _, n := range p.Names {
				slicesOf[n.Name] = true
			}
		}
	}
	if len(slicesOf) == 0 {
		return false
	}
	isSlice := func(e ast.Expr) bool {
		id, ok := ast.Unparen(e).(*ast.Ident)
		return ok && slicesOf[id.Name]
	}
	// A variable that a parameter is assigned to is the parameter in the IR.
	assign := func(to ast.Expr, value ast.Expr) {
		if id, ok := ast.Unparen(to).(*ast.Ident); ok && isSlice(value) {
			slicesOf[id.Name] = true
		}
	}
	ast.Inspect(f.decl.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.BinaryExpr:
			yes = yes || n.Op == token.REM
		case *ast.AssignStmt:
			yes = yes || n.Tok == token.REM_ASSIGN
			if len(n.Lhs) == len(n.Rhs) {
				for i, v := range n.Rhs {
					assign(n.Lhs[i], v)
				}
			}
		case *ast.ValueSpec:
			if len(n.Names) == len(n.Values) {
				for i, v := range n.Values {
					assign(n.Names[i], v)
				}
			}
		case *ast.CallExpr:
			switch fun := n.Fun.(type) {
			case *ast.Ident:
				if fun.Name == "len" || fun.Name == "cap" || fun.Name == "append" || fun.Name == "copy" {
					return true
				}
			case *ast.SelectorExpr:
				if x, ok := fun.X.(*ast.Ident); ok {
					if dep := s.imports[f.file][x.Name]; dep != nil && dep.Standard && !stdEven[dep.PkgPath+"."+fun.Sel.Name] && !f.declares(x.Name) {
						return true
					}
				}
			}
			yes = yes || slices.ContainsFunc(n.Args, isSlice)
		}
		return !yes
	})
	return yes
}

func (s *bodySyntax) mayBeSlice(f *ast.File, t ast.Expr) bool {
	for range 8 {
		id, ok := t.(*ast.Ident)
		if !ok {
			break
		}
		u := s.types[id.Name]
		if u == nil {
			// A type parameter, or of a package imported with a dot.
			return !basicTypes[id.Name] && id.Name != "error" && id.Name != "any"
		}
		t = u
	}
	switch t := t.(type) {
	case *ast.ArrayType:
		return t.Len == nil
	case *ast.SelectorExpr:
		x, ok := t.X.(*ast.Ident)
		if !ok {
			return true
		}
		dep := s.imports[f][x.Name]
		return dep == nil || !dep.Standard
	case *ast.StarExpr, *ast.MapType, *ast.ChanType, *ast.FuncType, *ast.InterfaceType, *ast.StructType:
		return false
	}
	return true
}

// mayBePure reports whether staticcheck may find that fd is pure: it has
// results, takes basic types and structs of them only, and does nothing that
// never is pure.
func (s *bodySyntax) mayBePure(fd *ast.FuncDecl) bool {
	if fd.Type.Results == nil {
		return false
	}
	params := fd.Type.Params.List
	if fd.Recv != nil {
		params = append(slices.Clone(fd.Recv.List), params...)
	}
	for _, p := range params {
		if s.notBasic(p.Type, 0) {
			return false
		}
	}
	pure := true
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.GoStmt, *ast.SelectStmt, *ast.SendStmt:
			pure = false
		case *ast.CallExpr:
			if id, ok := n.Fun.(*ast.Ident); ok && (id.Name == "panic" || id.Name == "append" || id.Name == "new") {
				pure = false
			}
		}
		return pure
	})
	return pure
}

// notBasic reports whether t is certainly neither a basic type nor a struct of
// such.
func (s *bodySyntax) notBasic(t ast.Expr, depth int) bool {
	switch t := t.(type) {
	case *ast.StarExpr, *ast.ArrayType, *ast.MapType, *ast.ChanType, *ast.FuncType, *ast.InterfaceType, *ast.Ellipsis:
		return true
	case *ast.ParenExpr:
		return s.notBasic(t.X, depth)
	case *ast.StructType:
		return slices.ContainsFunc(t.Fields.List, func(f *ast.Field) bool { return s.notBasic(f.Type, depth) })
	case *ast.Ident:
		if u := s.types[t.Name]; u != nil {
			return depth < 8 && s.notBasic(u, depth+1)
		}
		return t.Name == "error" || t.Name == "any"
	}
	return false
}

// mayNotBeNil reports whether SA4023 may read what staticcheck finds about the
// results of fd. It asks for an interface that is never nil and whose value
// may be: a result that some return gives a nil, or a pointer from memory that
// may hold one, is none of those, and importers assume as much of it anyway.
func (s *bodySyntax) mayNotBeNil(f *function) bool {
	return slices.Contains(s.openResults(f), true)
}

// openResults has for each result of f whether it is why mayNotBeNil holds.
func (s *bodySyntax) openResults(f *function) []bool {
	fd := f.decl
	if fd.Type.Results == nil {
		return nil
	}
	var open, converts []bool
	for _, r := range fd.Type.Results.List {
		for range max(1, len(r.Names)) {
			open, converts = append(open, s.mayBeNil(r.Type, 0)), append(converts, s.mayConvert(r.Type))
		}
	}
	s.eachReturn(f, fd.Body.List, func(n *ast.ReturnStmt) {
		if len(n.Results) != len(open) {
			return
		}
		for i, r := range n.Results {
			switch r := r.(type) {
			case *ast.Ident:
				open[i] = open[i] && r.Name != "nil"
			case *ast.IndexExpr, *ast.StarExpr:
				open[i] = open[i] && converts[i]
			case *ast.SelectorExpr:
				// A field, unless it is a name of another package.
				if x, ok := r.X.(*ast.Ident); !ok || s.imports[f.file][x.Name] == nil {
					open[i] = open[i] && converts[i]
				}
			}
		}
	})
	return open
}

// mayNotBeNilAmong has the declared functions that mayNotBeNil holds for.
func (s *bodySyntax) mayNotBeNilAmong(info *types.Info) map[types.Object]bool {
	out := map[types.Object]bool{}
	for _, f := range s.functions() {
		if s.mayNotBeNil(f) {
			out[info.Defs[f.decl.Name]] = true
		}
	}
	return out
}

// mayBeNil reports whether a value of type t may be nil.
func (s *bodySyntax) mayBeNil(t ast.Expr, depth int) bool {
	switch t := t.(type) {
	case *ast.ArrayType:
		return t.Len == nil
	case *ast.StructType:
		return false
	case *ast.ParenExpr:
		return s.mayBeNil(t.X, depth)
	case *ast.Ident:
		if u := s.types[t.Name]; u != nil {
			return depth >= 8 || s.mayBeNil(u, depth+1)
		}
		return !basicTypes[t.Name]
	}
	return true
}

// mayConvert reports whether returning a value as t may convert it to an
// interface, which is not nil then.
func (s *bodySyntax) mayConvert(t ast.Expr) bool {
	if id, ok := t.(*ast.Ident); ok && s.types[id.Name] != nil {
		t = s.types[id.Name]
	}
	switch t.(type) {
	case *ast.StarExpr, *ast.MapType, *ast.ChanType, *ast.ArrayType:
		return false
	}
	return true
}

// findNever fills never, which the functions of the package decide for each
// other.
func (s *bodySyntax) findNever(funcs []*function) {
	s.never = map[string]bool{}
	for changed := true; changed; {
		changed = false
		for _, f := range funcs {
			if name := f.decl.Name.Name; !s.never[name] && !s.returns(f) {
				s.never[name], changed = true, true
			}
		}
	}
}

// returns reports whether f certainly returns on some path that ctrlflow sees.
func (s *bodySyntax) returns(f *function) bool {
	if name := f.decl.Name.Name; s.byName && (strings.HasPrefix(name, "Fatal") || strings.HasPrefix(name, "Panic") || strings.HasPrefix(name, "Exit")) {
		return false
	}
	ret, end := s.reach(f, f.decl.Body.List)
	return ret || end
}

// reach reports whether list certainly reaches a return, and whether it
// certainly reaches its end.
func (s *bodySyntax) reach(f *function, list []ast.Stmt) (ret, end bool) {
	for _, stmt := range list {
		if ret, end = s.reachStmt(f, stmt); ret || !end {
			return ret, false
		}
	}
	return false, true
}

func (s *bodySyntax) reachStmt(f *function, stmt ast.Stmt) (ret, end bool) {
	switch stmt := stmt.(type) {
	case *ast.ReturnStmt:
		return true, false
	case *ast.BranchStmt:
		return false, false
	case *ast.ExprStmt:
		c, ok := stmt.X.(*ast.CallExpr)
		return false, !ok || !s.mayNotReturn(f, c)
	case *ast.BlockStmt:
		return s.reach(f, stmt.List)
	case *ast.LabeledStmt:
		return s.reachStmt(f, stmt.Stmt)
	case *ast.IfStmt:
		ret, end = s.reach(f, stmt.Body.List)
		if stmt.Else == nil {
			return ret, true
		}
		r, e := s.reachStmt(f, stmt.Else)
		return ret || r, end || e
	case *ast.ForStmt:
		if stmt.Cond != nil {
			return false, true
		}
		ret, _ = s.reach(f, stmt.Body.List)
		return ret, false
	case *ast.SwitchStmt:
		return s.reachClauses(f, stmt.Body, false)
	case *ast.TypeSwitchStmt:
		return s.reachClauses(f, stmt.Body, false)
	case *ast.SelectStmt:
		return s.reachClauses(f, stmt.Body, true)
	}
	return false, true
}

// reachClauses is reach for the clauses of a switch or select. every: one of
// them runs also without a default.
func (s *bodySyntax) reachClauses(f *function, body *ast.BlockStmt, every bool) (ret, end bool) {
	for _, c := range body.List {
		var list []ast.Stmt
		switch c := c.(type) {
		case *ast.CaseClause:
			list, every = c.Body, every || c.List == nil
		case *ast.CommClause:
			list = c.Body
		}
		r, e := s.reach(f, list)
		ret, end = ret || r, end || e
	}
	return ret, end || !every
}

// eachReturn calls on for the returns in list that certainly are reached, as far
// as an analyzer sees that does not judge conditions, and reports whether the
// end of list certainly is. A return after a call that may never return is not
// among them: go wants one after log.Fatal, and it says nothing about f.
func (s *bodySyntax) eachReturn(f *function, list []ast.Stmt, on func(*ast.ReturnStmt)) (end bool) {
	clauses := func(body *ast.BlockStmt, every bool) (end bool) {
		if slices.ContainsFunc(body.List, s.clauseStops) {
			return false
		}
		for _, c := range body.List {
			var list []ast.Stmt
			switch c := c.(type) {
			case *ast.CaseClause:
				list, every = c.Body, every || c.List == nil
			case *ast.CommClause:
				list = c.Body
			}
			end = s.eachReturn(f, list, on) || end
		}
		return end || !every
	}
	for _, stmt := range list {
		for l, ok := stmt.(*ast.LabeledStmt); ok; l, ok = stmt.(*ast.LabeledStmt) {
			stmt = l.Stmt
		}
		end := true
		switch stmt := stmt.(type) {
		case *ast.ReturnStmt:
			if !s.stops(stmt) {
				on(stmt)
			}
			end = false
		case *ast.BranchStmt:
			end = false
		case *ast.ExprStmt:
			c, ok := stmt.X.(*ast.CallExpr)
			end = !s.stops(stmt) && (!ok || !s.mayNotReturn(f, c))
		case *ast.BlockStmt:
			end = s.eachReturn(f, stmt.List, on)
		case *ast.AssignStmt, *ast.DeclStmt, *ast.IncDecStmt, *ast.SendStmt:
			end = !s.stops(stmt)
		case *ast.GoStmt:
			end = !slices.ContainsFunc(stmt.Call.Args, func(e ast.Expr) bool { return s.stops(e) })
		case *ast.DeferStmt:
			end = !slices.ContainsFunc(stmt.Call.Args, func(e ast.Expr) bool { return s.stops(e) })
		case *ast.IfStmt:
			if s.stops(stmt.Init) || s.stops(stmt.Cond) {
				return false
			}
			end = s.eachReturn(f, stmt.Body.List, on)
			if stmt.Else == nil {
				end = true
			} else if s.eachReturn(f, []ast.Stmt{stmt.Else}, on) {
				end = true
			}
		case *ast.ForStmt:
			if s.stops(stmt.Init) || stmt.Cond != nil && s.stops(stmt.Cond) {
				return false
			}
			s.eachReturn(f, stmt.Body.List, on)
			end = stmt.Cond != nil
		case *ast.RangeStmt:
			if s.stops(stmt.X) {
				return false
			}
			s.eachReturn(f, stmt.Body.List, on)
		case *ast.SwitchStmt:
			if s.stops(stmt.Init) || stmt.Tag != nil && s.stops(stmt.Tag) {
				return false
			}
			end = clauses(stmt.Body, false)
		case *ast.TypeSwitchStmt:
			if s.stops(stmt.Init) || s.stops(stmt.Assign) {
				return false
			}
			end = clauses(stmt.Body, false)
		case *ast.SelectStmt:
			end = clauses(stmt.Body, true)
		}
		if !end {
			return false
		}
	}
	return true
}

// stops reports whether n calls a function of the package that may never return
// for its value. Calls to other packages are taken to return one: the opposite
// would keep most bodies, for a function that hardly anyone writes.
func (s *bodySyntax) stops(n ast.Node) (yes bool) {
	if n == nil {
		return false
	}
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			switch fun := callee(n).(type) {
			case *ast.Ident:
				yes = yes || s.neverReturns(fun.Name)
			case *ast.SelectorExpr:
				yes = yes || s.neverReturns(fun.Sel.Name)
			}
		}
		return !yes
	})
	return yes
}

// clauseStops is stops for what a clause evaluates before its body.
func (s *bodySyntax) clauseStops(c ast.Stmt) bool {
	switch c := c.(type) {
	case *ast.CaseClause:
		return slices.ContainsFunc(c.List, func(e ast.Expr) bool { return s.stops(e) })
	case *ast.CommClause:
		return s.stops(c.Comm)
	}
	return false
}

// callee is the function that c calls, without type arguments.
func callee(c *ast.CallExpr) ast.Expr {
	fun := ast.Unparen(c.Fun)
	switch t := fun.(type) {
	case *ast.IndexExpr:
		return t.X
	case *ast.IndexListExpr:
		return t.X
	}
	return fun
}

// mayNotReturn reports whether a call may be to a function that never returns.
// A method of a type that is not known here may be one.
func (s *bodySyntax) mayNotReturn(f *function, c *ast.CallExpr) bool {
	switch fun := callee(c).(type) {
	case *ast.Ident:
		return fun.Name == "panic" || s.neverReturns(fun.Name) || s.dot[f.file]
	case *ast.SelectorExpr:
		name := fun.Sel.Name
		if x, ok := fun.X.(*ast.Ident); ok {
			if dep := s.imports[f.file][x.Name]; dep != nil && !f.declares(x.Name) {
				return s.importNeverReturns(dep, name)
			}
			if r := f.decl.Recv; r != nil && len(r.List) == 1 && len(r.List[0].Names) == 1 && r.List[0].Names[0].Name == x.Name && s.methods[receiverType(f.decl)][name] {
				return s.neverReturns(name)
			}
		}
		return s.seesOthers || stdNeverMethods[name] || s.neverReturns(name)
	}
	return false
}
