// Package rulescan decides from the source of a repository's Go rules
// whether their findings in a package depend only on what the cache knows
// about it. Two cutoffs need that: a package's entry outlives an API change
// of a dependency when nothing its source refers to changed, and an edit of
// go.mod. A rule that looks through an imported package's scope, or that
// reads go.mod itself, would keep findings that are no longer true.
//
// The scan works by permission. A rule may use the standard library
// packages listed here, a few packages of golang.org/x/tools, and any other
// package whose source passes the same scan. Whatever is not known to be
// harmless is a finding, and costs only time.
package rulescan

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/load"
)

const (
	analysisPath = "golang.org/x/tools/go/analysis"
	ssaPath      = "golang.org/x/tools/go/ssa"
	typeutilPath = "golang.org/x/tools/go/types/typeutil"
)

// harmless lists the packages a rule may import without their source being
// scanned: they read no file and look no object up by name, but for what
// allowed and denied hold back.
var harmless = set(
	"bufio", "bytes", "cmp", "container/heap", "container/list", "container/ring", "context",
	"crypto/sha256", "encoding/base64", "encoding/gob", "encoding/hex", "encoding/json", "errors", "flag", "fmt",
	"go/ast", "go/build/constraint", "go/constant", "go/format", "go/parser", "go/printer",
	"go/scanner", "go/token", "go/types", "go/version", "hash", "hash/fnv", "io", "iter", "log",
	"maps", "math", "math/big", "math/bits", "path", "path/filepath", "reflect", "regexp",
	"regexp/syntax", "slices", "sort", "strconv", "strings", "sync", "sync/atomic", "time",
	"unicode", "unicode/utf16", "unicode/utf8",
)

// harmlessTools are the packages of golang.org/x/tools treated likewise,
// when they come from the module cache as published.
var harmlessTools = set(
	analysisPath,
	"golang.org/x/tools/go/analysis/passes/buildssa",
	"golang.org/x/tools/go/analysis/passes/ctrlflow",
	"golang.org/x/tools/go/analysis/passes/inspect",
	"golang.org/x/tools/go/ast/astutil",
	"golang.org/x/tools/go/ast/edge",
	"golang.org/x/tools/go/ast/inspector",
	"golang.org/x/tools/go/cfg",
	ssaPath,
	typeutilPath,
)

// allowed names, for packages of which only a part is harmless, that part:
// functions, types, variables, and methods as "Type.Method".
var allowed = map[string]map[string]bool{
	"flag": set("FlagSet", "NewFlagSet", "Flag", "Value", "Getter", "ErrorHandling", "ContinueOnError", "ExitOnError", "PanicOnError",
		"FlagSet.*", "Value.*", "Getter.*"),
	"go/parser": set("ParseExpr", "Mode", "ParseComments", "SkipObjectResolution", "AllErrors"),
	"path/filepath": set("Base", "Clean", "Dir", "Ext", "FromSlash", "IsAbs", "IsLocal", "Join", "ListSeparator", "Match", "Rel",
		"Separator", "Split", "SplitList", "ToSlash", "VolumeName"),
	// The rest of reflect can call the methods this scan looks for.
	"reflect": set("TypeOf", "TypeFor", "Type", "Kind", "StructTag", "StructTag.*", "Type.Elem", "Type.Kind", "Type.Name", "Type.PkgPath", "Type.String", "Kind.String",
		"Bool", "Int", "Int64", "String", "Struct", "Slice", "Map", "Pointer", "Ptr", "Func", "Interface"),
	typeutilPath: set("Callee", "StaticCallee", "Map", "Map.*", "Hasher", "Hasher.*", "MakeHasher", "MethodSetCache", "MethodSetCache.*", "IntuitiveMethodSet"),
}

// denied names what a rule must not use of the harmless packages, besides
// the scopes and import lists that scan.accessor finds by their type. A
// field is given as ".Name".
var denied = map[string]map[string]bool{
	// An object with a fact need not be one the package refers to.
	analysisPath: set(".AllObjectFacts", ".AllPackageFacts", ".ReadFile", "Validate"),
	"go/token":   set("FileSet.Iterate", "FileSet.Read"),
	// These type-check source given as text, or a package again.
	"go/types": set("CheckExpr", "Checker", "Config", "Eval", "Importer", "ImporterFrom", "NewChecker"),
	// An SSA program holds every member of each imported package.
	ssaPath: set(".Members", "NewProgram", "Package.Const", "Package.Func", "Package.Type", "Package.Var", "Package.WriteTo", "Function.WriteTo", "WriteFunction",
		"Program.AllPackages", "Program.CreatePackage", "Program.ImportedPackage", "Program.Package", "Program.RuntimeTypes", "WritePackage"),
}

// Scan returns why the rules in the packages o.Patterns name may depend on
// more than the cutoffs know, one line for each reason; none means they do
// not. An error leaves the question open.
func Scan(o load.Options) ([]string, error) {
	g, err := load.Load(o)
	if err != nil {
		return nil, err
	}
	if err := g.WaitCgo(); err != nil {
		return nil, err
	}
	s := &scan{fset: token.NewFileSet(), modcache: g.GoEnv["GOMODCACHE"], seen: map[*load.Package]bool{}}
	for _, p := range g.Roots {
		s.reach(p)
	}
	if len(s.scanned) == 0 {
		return nil, fmt.Errorf("no package matches %s", strings.Join(o.Patterns, " "))
	}
	units := check.Check(g, check.Options{
		Fset:  s.fset,
		Sizes: types.SizesFor("gc", g.GoEnv["GOARCH"]),
		Mode: func(p *load.Package) check.Mode {
			if s.scanned[p] {
				return check.ModeFull
			}
			return check.ModeAPI
		},
		Refers: func(*load.Package) bool { return false },
	})
	for p := range s.scanned {
		u := units[p]
		switch {
		case u == nil || u.Types == nil || u.DepErrors || len(u.MissingTypes) > 0:
			return nil, fmt.Errorf("package %s does not type-check", p.PkgPath)
		case len(u.ParseErrors) > 0:
			return nil, u.ParseErrors[0]
		case len(u.TypeErrors) > 0:
			return nil, u.TypeErrors[0]
		}
		s.unit(u)
	}
	slices.Sort(s.reasons)
	return slices.Compact(s.reasons), nil
}

type scan struct {
	fset     *token.FileSet
	modcache string
	seen     map[*load.Package]bool
	scanned  map[*load.Package]bool
	reasons  []string
}

// reach marks p and what it imports, up to the packages known to be
// harmless, for the scan.
func (s *scan) reach(p *load.Package) {
	if s.seen[p] {
		return
	}
	s.seen[p] = true
	// An import of a standard library package that is not listed is
	// reported where it is written.
	if p.Standard || s.published(p) {
		return
	}
	if s.scanned == nil {
		s.scanned = map[*load.Package]bool{}
	}
	s.scanned[p] = true
	for _, d := range p.Imports {
		s.reach(d)
	}
}

// published reports whether p is a harmless package of golang.org/x/tools
// itself and not of a module that replaces it.
func (s *scan) published(p *load.Package) bool {
	return harmlessTools[p.PkgPath] && p.Module != nil && s.modcache != "" &&
		strings.HasPrefix(p.Module.Dir, filepath.Join(s.modcache, "golang.org", "x", "tools@"))
}

func (s *scan) report(pos token.Pos, format string, args ...any) {
	p := s.fset.PositionFor(pos, false)
	s.reasons = append(s.reasons, fmt.Sprintf("%s:%d: %s", p.Filename, p.Line, fmt.Sprintf(format, args...)))
}

func (s *scan) unit(u *check.Unit) {
	if u.Pkg.Cgo || len(u.Pkg.OtherFiles) > 0 {
		s.reasons = append(s.reasons, fmt.Sprintf("%s: has files that are not Go", u.Pkg.PkgPath))
	}
	standard := map[string]bool{}
	for _, d := range u.Pkg.Imports {
		standard[d.PkgPath] = d.Standard
	}
	for _, f := range u.Files {
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if (standard[path] || path == "unsafe" || path == "C") && !harmless[path] {
				s.report(imp.Pos(), "imports %s", path)
			}
		}
		ast.PreorderStack(f, nil, func(n ast.Node, stack []ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				if n.Body == nil {
					s.report(n.Pos(), "%s has no body", n.Name.Name)
				}
			case *ast.Ident:
				if obj := u.Info.Uses[n]; obj != nil {
					s.use(n, obj)
				}
			case *ast.SelectorExpr:
				s.accessor(u.Info, n, stack)
				s.position(u.Info, n, stack)
				s.passPackage(u.Info, n, stack)
			case *ast.CompositeLit:
				s.passLiteral(u.Info, n)
			}
			return true
		})
	}
}

// use reports a use of what a harmless package holds back.
func (s *scan) use(id *ast.Ident, obj types.Object) {
	if obj.Pkg() == nil {
		return
	}
	if _, ok := obj.(*types.PkgName); ok {
		return
	}
	path := obj.Pkg().Path()
	allow, deny := allowed[path], denied[path]
	if allow == nil && deny == nil {
		return
	}
	name, recv := obj.Name(), ""
	switch o := obj.(type) {
	case *types.Func:
		if r := o.Signature().Recv(); r != nil {
			if recv = typeName(r.Type()); recv == "" {
				recv = "?"
			}
		}
	case *types.Var:
		if o.IsField() {
			if deny["."+name] {
				s.report(id.Pos(), "uses %s, field %s", path, name)
			}
			return
		}
	}
	// What is left without a receiver and outside the package's scope is
	// local to a declaration, such as a type parameter.
	if recv == "" && obj.Parent() != obj.Pkg().Scope() {
		return
	}
	if recv != "" {
		name = recv + "." + name
	}
	if deny[name] || allow != nil && !allow[name] && (recv == "" || !allow[recv+".*"]) {
		s.report(id.Pos(), "uses %s.%s", path, name)
	}
}

// accessor reports a selection that can give the scope of a package other
// than the one analyzed, or an import list. It goes by the type of the
// result, so that a method called through an interface counts too.
func (s *scan) accessor(info *types.Info, sel *ast.SelectorExpr, stack []ast.Node) {
	fn, ok := info.Uses[sel.Sel].(*types.Func)
	if !ok {
		return
	}
	version := fn.Name() == "GoVersion"
	results := fn.Signature().Results()
	if !version && !givesScope(results) || ownPackage(info, sel.X) {
		return
	}
	// Every scope was looked at where it came from, and a scope of the
	// analyzed package leads only to its own and the universe.
	if !version && (isType(info.Types[sel.X].Type, "go/types", "Scope") || results.Len() == 1 && isType(results.At(0).Type(), "go/types", "Scope") && compared(sel, stack)) {
		return
	}
	s.report(sel.Sel.Pos(), "looks through %s.%s", types.ExprString(sel.X), sel.Sel.Name)
}

// position reports a position in a file asked for something other than the
// analyzed syntax: an object of a dependency moves without a change that
// the cache tracks.
func (s *scan) position(info *types.Info, sel *ast.SelectorExpr, stack []ast.Node) {
	fn, ok := info.Uses[sel.Sel].(*types.Func)
	if !ok || fn.Pkg() == nil || fn.Pkg().Path() != "go/token" {
		return
	}
	switch fn.Name() {
	case "Position", "PositionFor", "File":
	default:
		return
	}
	if r := fn.Signature().Recv(); r == nil || typeName(r.Type()) != "FileSet" {
		return
	}
	if len(stack) > 0 {
		if call, ok := stack[len(stack)-1].(*ast.CallExpr); ok && call.Fun == sel && len(call.Args) > 0 && ownSyntax(info, call.Args[0]) {
			return
		}
	}
	s.report(sel.Sel.Pos(), "asks for the %s of what may be another package's", fn.Name())
}

// ownSyntax reports whether e is a position taken from a go/ast node, as
// n.Pos() or file.FileStart: a rule has the syntax of its package only.
func ownSyntax(info *types.Info, e ast.Expr) bool {
	e = ast.Unparen(e)
	if call, ok := e.(*ast.CallExpr); ok {
		e = ast.Unparen(call.Fun)
	}
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	obj := info.Uses[sel.Sel]
	return obj != nil && obj.Pkg() != nil && obj.Pkg().Path() == "go/ast"
}

// passPackage reports a use of an analysis.Pass's Pkg field that can make
// it another package, on which ownPackage relies: an assignment to it, or
// its address.
func (s *scan) passPackage(info *types.Info, sel *ast.SelectorExpr, stack []ast.Node) {
	if !ownPackage(info, sel) {
		return
	}
	var n ast.Node = sel
	i := len(stack) - 1
	for ; i >= 0; i-- {
		if _, ok := stack[i].(*ast.ParenExpr); !ok {
			break
		}
		n = stack[i]
	}
	if i < 0 {
		return
	}
	switch p := stack[i].(type) {
	case *ast.AssignStmt:
		if !slices.ContainsFunc(p.Lhs, func(e ast.Expr) bool { return e == n }) {
			return
		}
	case *ast.RangeStmt:
		if p.Key != n && p.Value != n {
			return
		}
	case *ast.UnaryExpr:
		if p.Op != token.AND {
			return
		}
	default:
		return
	}
	s.report(sel.Pos(), "gives a Pass another package")
}

// passLiteral reports an analysis.Pass made with a package that is not
// another Pass's.
func (s *scan) passLiteral(info *types.Info, lit *ast.CompositeLit) {
	if !isType(info.Types[lit].Type, analysisPath, "Pass") {
		return
	}
	for _, e := range lit.Elts {
		kv, ok := e.(*ast.KeyValueExpr)
		if ok {
			if id, isID := kv.Key.(*ast.Ident); !isID || id.Name != "Pkg" || ownPackage(info, kv.Value) {
				continue
			}
		}
		s.report(e.Pos(), "gives a Pass another package")
	}
}

// ownPackage reports whether e is the Pkg field of an analysis.Pass.
func ownPackage(info *types.Info, e ast.Expr) bool {
	sel, ok := ast.Unparen(e).(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Pkg" {
		return false
	}
	v, ok := info.Uses[sel.Sel].(*types.Var)
	return ok && v.IsField() && v.Pkg() != nil && v.Pkg().Path() == analysisPath
}

// compared reports whether sel, found under stack, is called and the result
// only compared, as in obj.Parent() == obj.Pkg().Scope(): that tells
// about an object the rule already has.
func compared(sel *ast.SelectorExpr, stack []ast.Node) bool {
	i := len(stack) - 1
	if i < 0 {
		return false
	}
	if call, ok := stack[i].(*ast.CallExpr); !ok || call.Fun != sel {
		return false
	}
	for i--; i >= 0; i-- {
		switch n := stack[i].(type) {
		case *ast.ParenExpr:
			continue
		case *ast.BinaryExpr:
			return n.Op == token.EQL || n.Op == token.NEQ
		}
		return false
	}
	return false
}

// givesScope reports whether t holds a *types.Scope or a list of packages,
// or of a type parameter, which can stand for a package.
func givesScope(t types.Type) bool {
	seen := map[types.Type]bool{}
	var in func(t types.Type, many bool) bool
	in = func(t types.Type, many bool) bool {
		if t == nil || seen[t] {
			return false
		}
		switch t := types.Unalias(t).(type) {
		case *types.Tuple:
			for v := range t.Variables() {
				if in(v.Type(), many) {
					return true
				}
			}
		case *types.Pointer:
			return in(t.Elem(), many)
		case *types.Slice:
			return in(t.Elem(), true)
		case *types.Array:
			return in(t.Elem(), true)
		case *types.Chan:
			return in(t.Elem(), true)
		case *types.Map:
			return in(t.Key(), true) || in(t.Elem(), true)
		case *types.Signature:
			return in(t.Results(), many) || in(t.Params(), many)
		case *types.TypeParam:
			return many
		case *types.Named:
			if isType(t, "go/types", "Scope") || many && isType(t, "go/types", "Package") {
				return true
			}
			seen[t] = true
			for a := range t.TypeArgs().Types() {
				if in(a, true) {
					return true
				}
			}
		}
		return false
	}
	return in(t, false)
}

func isType(t types.Type, path, name string) bool {
	if t == nil {
		return false
	}
	t = types.Unalias(t)
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	n, ok := t.(*types.Named)
	return ok && n.Obj().Name() == name && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == path
}

func typeName(t types.Type) string {
	t = types.Unalias(t)
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	if n, ok := t.(*types.Named); ok {
		return n.Obj().Name()
	}
	return ""
}

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}
