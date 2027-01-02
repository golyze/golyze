package buildir

import (
	"go/ast"
	"go/types"
	"slices"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/ctrlflow"
	"honnef.co/go/tools/go/ir"
	"honnef.co/go/tools/go/types/typeutil"

	"github.com/golyze/golyze/internal/readers"
)

// Func is a declared function whose IR is not built yet.
type Func struct {
	Info *types.Info
	CFGs *ctrlflow.CFGs
	// NoReturn reports whether a call of a function ends the block in the IR.
	NoReturn func(*types.Func) bool
	Decl     *ast.FuncDecl
	Obj      *types.Func
}

// Need says whether an analyzer may use the IR of a function's body. When the function
// alone does not tell, visit is called with each node of the declaration, until it returns
// true, and then with nil. A Need that says no for a function that the analyzer reports
// something in loses the finding.
type Need func(f *Func) (needed bool, visit func(ast.Node) bool)

var (
	needs = map[*analysis.Analyzer]Need{}
	// calls has the names of the functions that an analyzer looks for calls of.
	calls = map[*analysis.Analyzer][]string{}
)

func init() { readers.Want(Analyzer) }

// Needs tells which functions a needs the IR of. As long as one reader of the IR has not
// said so, all functions are built.
func Needs(a *analysis.Analyzer, need Need) { needs[a] = need }

// NeedsCallers is Needs for an analyzer that looks only at functions that call one of
// those named, or have it as a value.
func NeedsCallers(a *analysis.Analyzer, names ...string) { calls[a] = append(calls[a], names...) }

// callees has the analyzers of ReadsCallees.
var callees = map[*analysis.Analyzer]func(*analysis.Pass) func(*ast.FuncDecl) bool{}

// ReadsCallees tells that a reports calls for what is in the body of the function that is
// called, which can be in a generated file. need is called once for a package, and what
// it returns says whether a may find something in the body of a function. An analyzer
// that does not call this can lose findings.
func ReadsCallees(a *analysis.Analyzer, need func(*analysis.Pass) func(*ast.FuncDecl) bool) {
	callees[a] = need
}

// readAsCallee returns what the readers of the IR said with ReadsCallees, together.
func readAsCallee(pass *analysis.Pass) func(*ast.FuncDecl) bool {
	l, known := readers.Of(pass)
	var needs []func(*ast.FuncDecl) bool
	for a, need := range callees {
		if !known || slices.Contains(l, a) {
			needs = append(needs, need(pass))
		}
	}
	return func(fd *ast.FuncDecl) bool {
		return slices.ContainsFunc(needs, func(need func(*ast.FuncDecl) bool) bool { return need(fd) })
	}
}

// Told reports whether a said which functions it needs.
func Told(a *analysis.Analyzer) bool { return needs[a] != nil || calls[a] != nil }

// selection is what the readers of the IR need together.
type selection struct {
	needs []Need
	names map[string]bool
	// short has the last parts of the names, which rule out most functions.
	short map[string]bool
}

// selectionOf returns nil when all functions are needed.
func selectionOf(l readers.List) *selection {
	s := &selection{names: map[string]bool{}, short: map[string]bool{}}
	for _, a := range l {
		if !Told(a) {
			return nil
		}
		if need := needs[a]; need != nil {
			s.needs = append(s.needs, need)
		}
		for _, name := range calls[a] {
			s.names[name] = true
			s.short[shortName(name)] = true
		}
	}
	return s
}

func shortName(name string) string {
	for i := len(name) - 1; i >= 0; i-- {
		if name[i] == '.' || name[i] == ')' {
			return name[i+1:]
		}
	}
	return name
}

// built reports whether the IR of f's body is needed. That of a generic function always
// is, as its instances are built from its declaration.
func (s *selection) built(f *Func, fullName func(*types.Func) string) bool {
	sig := f.Obj.Signature()
	if sig.TypeParams().Len() > 0 || sig.RecvTypeParams().Len() > 0 {
		return true
	}
	var visits []func(ast.Node) bool
	for _, need := range s.needs {
		needed, visit := need(f)
		if needed {
			return true
		}
		if visit != nil {
			visits = append(visits, visit)
		}
	}
	found := false
	ast.Inspect(f.Decl, func(n ast.Node) bool {
		if found || n == nil {
			return false
		}
		if id, ok := n.(*ast.Ident); ok && s.short[id.Name] {
			if fn, ok := f.Info.Uses[id].(*types.Func); ok && s.names[fullName(fn)] {
				found = true
				return false
			}
		}
		for _, visit := range visits {
			if visit(n) {
				found = true
				return false
			}
		}
		return true
	})
	for _, visit := range visits {
		found = found || visit(nil)
	}
	return found
}

// skipUnread leaves the functions that no reader of the IR needs with their parameters
// only, as skipGenerated does.
func skipUnread(pass *analysis.Pass, irpkg *ir.Package, noReturn func(*types.Func) bool) {
	l, known := readers.Of(pass)
	if !known {
		return
	}
	s := selectionOf(l)
	if s == nil {
		return
	}
	cfgs := pass.ResultOf[ctrlflow.Analyzer].(*ctrlflow.CFGs)
	names := map[*types.Func]string{}
	fullName := func(fn *types.Func) string {
		name, ok := names[fn]
		if !ok {
			name = typeutil.FuncName(fn)
			names[fn] = name
		}
		return name
	}
	for _, fn := range irpkg.Functions {
		fd, ok := fn.Syntax().(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		obj, ok := fn.Object().(*types.Func)
		if !ok || s.built(&Func{Info: pass.TypesInfo, CFGs: cfgs, NoReturn: noReturn, Decl: fd, Obj: obj}, fullName) {
			continue
		}
		dropBody(fn, fd)
	}
}
