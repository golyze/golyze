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
//
// Some of what a rule can look at beyond the references of a package can be
// followed too, when it is known what that is: Follows says it.
//
// The scan also finds the rules that keep state between packages, which cannot run
// on two at once, see Stateful, and those that open files by themselves, see Opening.
// Result.Located has what tells them where their source is.
package rulescan

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/lazyregexp"
	"github.com/golyze/golyze/internal/load"
)

const (
	analysisPath = "golang.org/x/tools/go/analysis"
	// Since Go 1.28 the types of analysisPath are aliases for those of this package.
	stdAnalysisPath = "go/analysis"
	ssaPath         = "golang.org/x/tools/go/ssa"
	typeutilPath    = "golang.org/x/tools/go/types/typeutil"
)

// harmless lists the packages a rule may import without their source being
// scanned: they read no file and look no object up by name, but for what
// allowed and denied hold back.
var harmless = set(
	"bufio", "bytes", "cmp", "container/heap", "container/list", "container/ring", "context",
	"crypto/sha256", "encoding/base64", "encoding/gob", "encoding/hex", "encoding/json", "errors", "flag", "fmt",
	"go/ast", "go/build/constraint", "go/constant", "go/format", "go/parser", "go/printer",
	"go/scanner", "go/token", "go/types", "go/version", "hash", "hash/fnv", "io", "iter", "log",
	"maps", "math", "math/big", "math/bits", "os", "path", "path/filepath", "reflect", "regexp",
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
	"os":        set("Stdout", "Stderr", "File", "File.Close", "File.Name", "File.Write", "File.WriteString", "ErrNotExist", "IsNotExist", "PathSeparator"),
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
	analysisPath: set("Validate"),
	"go/token":   set("FileSet.Iterate", "FileSet.Read"),
	// These type-check source given as text, or a package again.
	"go/types": set("CheckExpr", "Checker", "Config", "Eval", "Importer", "ImporterFrom", "NewChecker"),
	// An SSA program holds every member of each imported package.
	ssaPath: set(".Members", "NewProgram", "Package.WriteTo", "Function.WriteTo", "WriteFunction",
		"Program.CreatePackage", "Program.RuntimeTypes", "WritePackage"),
}

// Follows is what the findings of the rules in a package can depend on
// besides what its source refers to and the facts of its imports.
type Follows struct {
	// Names are strings of the rules. An object of any package that the
	// package imports, directly or not, counts when its name is in one of them.
	Names []string
	// Imports: which packages those import, and their versions of Go.
	Imports bool
	// Facts: the facts of any package that it imports, directly or not.
	Facts bool
	// Positions: where the objects that it refers to are declared, or what is
	// written there when Files is set too.
	Positions bool
	// Files: the content of files.
	Files bool
	// GoMod: go.mod can be one of these files.
	GoMod bool

	// imported: a fact of one object or package. Those that the analyzed source
	// refers to are tracked without this.
	imported bool
}

// follow maps what a rule uses of the harmless packages to what the cache
// has to follow for it.
var follow = map[string]map[string]func(*Follows){
	analysisPath: {
		// An object with a fact need not be one the package refers to.
		".AllObjectFacts":    func(f *Follows) { f.Facts, f.Imports = true, true },
		".AllPackageFacts":   func(f *Follows) { f.Facts, f.Imports = true, true },
		".ImportObjectFact":  func(f *Follows) { f.imported = true },
		".ImportPackageFact": func(f *Follows) { f.imported = true },
		".ReadFile":          func(f *Follows) { f.Files = true },
	},
	"go/parser": {"ParseFile": func(f *Follows) { f.Files = true }},
	"os": {
		"Open":      func(f *Follows) { f.Files = true },
		"ReadFile":  func(f *Follows) { f.Files = true },
		"File.Read": func(f *Follows) { f.Files = true },
	},
	ssaPath: {
		"Program.AllPackages":     func(f *Follows) { f.Imports = true },
		"Program.ImportedPackage": func(f *Follows) { f.Imports = true },
		"Program.Package":         func(f *Follows) { f.Imports = true },
	},
}

// byName are the methods that look an object of a package up by the name they
// are given.
var byName = map[string]map[string]bool{
	"go/types": set("Scope.Lookup"),
	ssaPath:    set("Package.Const", "Package.Func", "Package.Type", "Package.Var"),
}

// Result is what the source of rules says about them.
type Result struct {
	Follows Follows
	// Held says why the findings may depend on more than the cutoffs can follow,
	// one line for each reason; none means they do not.
	Held []string
	// Stateful are the rules that keep state between packages.
	Stateful []Stateful
	// Opening are the rules that can open files by themselves.
	Opening []Opening
	// Located says what can tell the rules where their source was when they were
	// compiled, one line for each place.
	Located []string
	// Exits are the places in the modules of the rules where one can end the process
	// as if the run had passed.
	Exits []string
}

// Scan reads the rules in the packages that o.Patterns name. An error leaves all
// questions open.
func Scan(o load.Options) (res Result, err error) {
	// A rule that the scan has not foreseen must not end every run.
	defer func() {
		if r := recover(); r != nil {
			res, err = Result{}, fmt.Errorf("the scan of the Go rules failed: %v", r)
		}
	}()
	c, err := read(o)
	if err != nil {
		return Result{}, err
	}
	return c.scan(c.roots)
}

// checked are packages with rules, type-checked with what they import.
type checked struct {
	fset     *token.FileSet
	roots    []*load.Package
	units    map[*load.Package]*check.Unit
	modcache string
}

func read(o load.Options) (*checked, error) {
	g, err := load.Load(o)
	if err != nil {
		return nil, err
	}
	defer g.StopCgo()
	if err := g.WaitCgo(); err != nil {
		return nil, err
	}
	c := &checked{fset: token.NewFileSet(), roots: g.Roots, modcache: g.GoEnv["GOMODCACHE"]}
	s := c.reached(c.roots)
	if len(s.scanned) == 0 {
		return nil, fmt.Errorf("no package matches %s", strings.Join(o.Patterns, " "))
	}
	c.units = check.Check(g, check.Options{
		Fset:  c.fset,
		Sizes: types.SizesFor("gc", g.GoEnv["GOARCH"]),
		Mode: func(p *load.Package) check.Mode {
			if s.scanned[p] {
				return check.ModeFull
			}
			return check.ModeAPI
		},
		Refers: func(*load.Package) bool { return false },
	})
	return c, nil
}

// reached starts a scan of the packages.
func (c *checked) reached(roots []*load.Package) *scan {
	s := &scan{fset: c.fset, modcache: c.modcache, seen: map[*load.Package]bool{}, own: map[string]bool{}}
	for _, p := range roots {
		if p.Module != nil {
			s.own[p.Module.Path] = true
		}
		s.reach(p)
	}
	return s
}

// scan reads the rules in some of the packages.
func (c *checked) scan(packages []*load.Package) (Result, error) {
	s := c.reached(packages)
	if err := s.read(c.units, packages); err != nil {
		return Result{}, err
	}
	slices.Sort(s.reasons)
	slices.Sort(s.places)
	slices.Sort(s.exits)
	s.follows.GoMod = s.follows.Files && s.goMod
	slices.Sort(s.follows.Names)
	s.follows.Names = slices.Compact(s.follows.Names)
	if s.follows.imported {
		s.follows.imported = false
		s.follows.Facts = s.follows.Facts || s.follows.Imports || len(s.follows.Names) > 0
	}
	return Result{Follows: s.follows, Held: slices.Compact(s.reasons), Stateful: s.state, Opening: s.opened, Located: slices.Compact(s.places), Exits: slices.Compact(s.exits)}, nil
}

func (s *scan) read(units map[*load.Package]*check.Unit, packages []*load.Package) error {
	scanned := map[*load.Package]*check.Unit{}
	byID := func(a, b *load.Package) int { return cmp.Compare(a.ID, b.ID) }
	for _, p := range slices.SortedFunc(maps.Keys(s.scanned), byID) {
		u := units[p]
		if u != nil {
			// The go command can be newer than golyze, and golang.org/x/tools has files
			// for each release.
			u.TypeErrors = slices.DeleteFunc(u.TypeErrors, check.ForNewerGo)
		}
		switch {
		case u == nil || u.Types == nil || u.DepErrors || len(u.MissingTypes) > 0:
			return fmt.Errorf("package %s does not type-check", p.PkgPath)
		case len(u.ParseErrors) > 0:
			return u.ParseErrors[0]
		case len(u.TypeErrors) > 0:
			return u.TypeErrors[0]
		}
		scanned[p] = u
		s.located(u)
	}
	var roots []*check.Unit
	for _, p := range packages {
		if u := scanned[p]; u != nil {
			roots = append(roots, u)
		}
	}
	src := newSource(scanned)
	for _, prog := range src.programs(roots) {
		s.flows = newFlows(prog)
		for _, r := range prog.regions {
			s.region(r)
		}
	}
	s.stateful(src, roots)
	return nil
}

type scan struct {
	fset     *token.FileSet
	flows    *flows
	follows  Follows
	modcache string
	seen     map[*load.Package]bool
	notGo    map[*check.Unit]bool // reported
	scanned  map[*load.Package]bool
	reasons  []string
	state    []Stateful
	opened   []Opening
	places   []string
	exits    []string
	own      map[string]bool // the modules of the rules, by path
	goMod    bool            // see namesGoMod
}

// reach marks p and what it imports, up to the packages known to be
// harmless, for the scan.
func (s *scan) reach(p *load.Package) {
	if s.seen[p] {
		return
	}
	s.seen[p] = true
	// What is used of a standard library package that is not listed is
	// reported where it is used.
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
	return harmlessTools[p.PkgPath] && s.unchanged(p)
}

// unchanged reports whether p is of golang.org/x/tools as published.
func (s *scan) unchanged(p *load.Package) bool {
	return p.Module != nil && s.modcache != "" &&
		strings.HasPrefix(p.Module.Dir, filepath.Join(s.modcache, "golang.org", "x", "tools@"))
}

func (s *scan) report(pos token.Pos, format string, args ...any) {
	p := s.fset.PositionFor(pos, false)
	s.reasons = append(s.reasons, fmt.Sprintf("%s:%d: %s", p.Filename, p.Line, fmt.Sprintf(format, args...)))
}

func (s *scan) region(r region) {
	u := r.unit
	if (u.Pkg.Cgo || len(u.Pkg.OtherFiles) > 0) && !s.notGo[u] {
		if s.notGo == nil {
			s.notGo = map[*check.Unit]bool{}
		}
		s.notGo[u] = true
		s.reasons = append(s.reasons, fmt.Sprintf("%s: has files that are not Go", u.Pkg.PkgPath))
	}
	ast.PreorderStack(r.node, nil, func(n ast.Node, stack []ast.Node) bool {
		if e, ok := n.(ast.Expr); ok {
			s.goMod = s.goMod || s.namesGoMod(u.Info, e)
		}
		switch n := n.(type) {
		case *ast.FuncDecl:
			if n.Body == nil {
				s.report(n.Pos(), "%s has no body", n.Name.Name)
			}
		case *ast.Ident:
			if obj := u.Info.Uses[n]; obj != nil {
				s.use(n, obj)
				s.exit(u, n, obj, stack)
				s.lookup(u.Info, n, obj, stack)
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

// goModName matches the name of go.mod, and a part of it such as "%s.mod". Other
// words with these letters, such as "mode", are common in rules.
var goModName = lazyregexp.New(`(?i)mod(?:file|[^a-z]|$)`)

// namesGoMod reports whether e is a string that can be a part of the name of
// go.mod, one from an embedded file, or analysis.Module.GoMod, which has the name. A rule cannot list a directory, so without
// such a string it opens go.mod only when an option or a file that it reads says so.
func (s *scan) namesGoMod(info *types.Info, e ast.Expr) bool {
	if v := info.Types[e].Value; v != nil && v.Kind() == constant.String {
		return goModName.Get().MatchString(constant.StringVal(v))
	}
	id, ok := e.(*ast.Ident)
	if !ok || info.Uses[id] == nil {
		return false
	}
	return id.Name == "GoMod" || s.flows.p.embeds[info.Uses[id]]
}

// lookup reports a use of a method that finds an object by its name, unless
// the name comes from the source of the rules. The scope of the analyzed
// package leads only to its own objects.
func (s *scan) lookup(info *types.Info, id *ast.Ident, obj types.Object, stack []ast.Node) {
	fn, ok := obj.(*types.Func)
	if !ok || fn.Pkg() == nil || fn.Signature().Recv() == nil || !byName[fn.Pkg().Path()][typeName(fn.Signature().Recv().Type())+"."+fn.Name()] {
		return
	}
	sel, ok := parent(stack).(*ast.SelectorExpr)
	if ok {
		x := ast.Unparen(sel.X)
		if fn.Pkg().Path() == "go/types" {
			// Every other scope was looked at where it came from.
			call, isCall := x.(*ast.CallExpr)
			if !isCall {
				return
			}
			from, isSel := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			if isSel && ownPackage(info, from.X) {
				return
			}
		}
		if call := called(sel, stack[:len(stack)-1]); call != nil {
			if itself(info, sel, call, stack) {
				return
			}
			if names, ok := s.flows.constants(info, call.Args[0]); ok {
				s.follows.Names = append(s.follows.Names, names...)
				return
			}
		}
	}
	s.report(id.Pos(), "looks up a name that is not in its source with %s", fn.Name())
}

// called is the call of the function e, found under stack, or nil.
func called(e ast.Expr, stack []ast.Node) *ast.CallExpr {
	if call, ok := parent(stack).(*ast.CallExpr); ok && ast.Unparen(call.Fun) == e {
		return call
	}
	return nil
}

// itself reports whether the lookup only asks whether an object that the rule
// has is the one of its package with its name, as in
// obj.Pkg().Scope().Lookup(obj.Name()) == obj.
func itself(info *types.Info, sel *ast.SelectorExpr, call *ast.CallExpr, stack []ast.Node) bool {
	part := func(e ast.Expr, method string) ast.Expr {
		c, ok := ast.Unparen(e).(*ast.CallExpr)
		if !ok {
			return nil
		}
		f, ok := ast.Unparen(c.Fun).(*ast.SelectorExpr)
		if !ok || f.Sel.Name != method {
			return nil
		}
		return f.X
	}
	variable := func(e ast.Expr) types.Object {
		id, ok := ast.Unparen(e).(*ast.Ident)
		if !ok {
			return nil
		}
		v, _ := info.Uses[id].(*types.Var)
		if v == nil {
			return nil
		}
		return v
	}
	scope := part(sel.X, "Scope")
	if scope == nil {
		return false
	}
	pkg, named := part(scope, "Pkg"), part(call.Args[0], "Name")
	if pkg == nil || named == nil {
		return false
	}
	obj := variable(pkg)
	if obj == nil || variable(named) != obj {
		return false
	}
	for _, s := range slices.Backward(stack) {
		if cmp, ok := s.(*ast.BinaryExpr); ok {
			return (cmp.Op == token.EQL || cmp.Op == token.NEQ) &&
				(ast.Unparen(cmp.X) == call && variable(cmp.Y) == obj || ast.Unparen(cmp.Y) == call && variable(cmp.X) == obj)
		}
		switch s.(type) {
		case *ast.SelectorExpr, *ast.CallExpr, *ast.ParenExpr:
		default:
			return false
		}
	}
	return false
}

// use reports a use of what a harmless package holds back.
func (s *scan) use(id *ast.Ident, obj types.Object) {
	if obj.Pkg() == nil {
		return
	}
	if _, ok := obj.(*types.PkgName); ok {
		return
	}
	path := pathOf(obj.Pkg())
	if !s.flows.p.packages[obj.Pkg()] && !harmless[path] && !harmlessTools[path] {
		s.report(id.Pos(), "uses %s.%s", path, obj.Name())
		return
	}
	allow, deny, follow := allowed[path], denied[path], follow[path]
	if allow == nil && deny == nil && follow == nil || s.flows.p.packages[obj.Pkg()] {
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
			if add := follow["."+name]; add != nil {
				add(&s.follows)
			}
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
	if add := follow[name]; add != nil {
		add(&s.follows)
		return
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
	sig := fn.Signature()
	if t, ok := info.TypeOf(sel).(*types.Signature); ok {
		sig = t // with the type arguments of a generic function
	}
	results := sig.Results()
	recv := fn.Signature().Recv()
	scope, packages := givesScope(results, recv != nil && types.IsInterface(recv.Type()))
	if !version && !scope && !packages || ownPackage(info, sel.X) {
		return
	}
	if !scope {
		s.follows.Imports = true
		return
	}
	// Every scope was looked at where it came from, and a scope of the
	// analyzed package leads only to its own and the universe.
	if !version && (isType(info.Types[sel.X].Type, "go/types", "Scope") || results.Len() == 1 && isType(results.At(0).Type(), "go/types", "Scope") && compared(sel, stack)) {
		return
	}
	if results.Len() == 1 && isType(results.At(0).Type(), "go/types", "Scope") && lookedUp(sel, stack) {
		return
	}
	s.report(sel.Sel.Pos(), "looks through %s.%s", types.ExprString(sel.X), sel.Sel.Name)
}

// position finds a position in a file asked for something other than the
// analyzed syntax: an object of a dependency moves without a change of what
// it is.
func (s *scan) position(info *types.Info, sel *ast.SelectorExpr, stack []ast.Node) {
	fn, ok := info.Uses[sel.Sel].(*types.Func)
	if !ok || fn.Pkg() == nil {
		return
	}
	switch fn.Name() {
	case "Position", "PositionFor", "File":
	default:
		return
	}
	r := fn.Signature().Recv()
	if r == nil {
		return
	}
	if types.IsInterface(r.Type()) {
		// A FileSet can be behind an interface that takes a position.
		if !takesPos(fn.Signature()) {
			return
		}
	} else if fn.Pkg().Path() != "go/token" || typeName(r.Type()) != "FileSet" {
		return
	}
	if len(stack) > 0 {
		if call, ok := stack[len(stack)-1].(*ast.CallExpr); ok && call.Fun == sel && len(call.Args) > 0 && ownSyntax(info, call.Args[0]) {
			return
		}
	}
	s.follows.Positions = true
}

// takesPos reports whether the first parameter of sig is a token.Pos, or a type
// parameter, which can stand for one.
func takesPos(sig *types.Signature) bool {
	if sig.Params().Len() == 0 {
		return false
	}
	t := sig.Params().At(0).Type()
	_, param := types.Unalias(t).(*types.TypeParam)
	return param || isType(t, "go/token", "Pos")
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
	return ok && v.IsField() && v.Pkg() != nil && pathOf(v.Pkg()) == analysisPath
}

// lookedUp reports whether sel, found under stack, is called and the scope it
// gives only used for Lookup, which scan.lookup judges.
func lookedUp(sel *ast.SelectorExpr, stack []ast.Node) bool {
	call := called(sel, stack)
	if call == nil {
		return false
	}
	for i, s := range slices.Backward(stack) {
		if s == call {
			x, ok := parent(stack[:i]).(*ast.SelectorExpr)
			return ok && x.Sel.Name == "Lookup"
		}
	}
	return false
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

// givesScope reports whether t holds a *types.Scope, and whether it holds a
// list of packages. A type parameter can stand for either in what a method of
// an interface returns (open). A generic function returns what it is given, and
// that was looked at where it came from.
func givesScope(t types.Type, open bool) (scope, packages bool) {
	seen := map[types.Type]bool{}
	var in func(t types.Type, many bool)
	in = func(t types.Type, many bool) {
		if t == nil || seen[t] {
			return
		}
		switch t := types.Unalias(t).(type) {
		case *types.Tuple:
			for v := range t.Variables() {
				in(v.Type(), many)
			}
		case *types.Pointer:
			in(t.Elem(), many)
		case *types.Slice:
			in(t.Elem(), true)
		case *types.Array:
			in(t.Elem(), true)
		case *types.Chan:
			in(t.Elem(), true)
		case *types.Map:
			in(t.Key(), true)
			in(t.Elem(), true)
		case *types.Signature:
			in(t.Results(), many)
			in(t.Params(), many)
		case *types.TypeParam:
			scope = scope || open
		case *types.Named:
			scope = scope || isType(t, "go/types", "Scope")
			packages = packages || many && isType(t, "go/types", "Package")
			seen[t] = true
			for a := range t.TypeArgs().Types() {
				in(a, true)
			}
		}
	}
	in(t, false)
	return scope, packages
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
	return ok && n.Obj().Name() == name && n.Obj().Pkg() != nil && pathOf(n.Obj().Pkg()) == path
}

// pathOf is the path of a package, analysisPath for both that have its types.
func pathOf(p *types.Package) string {
	if p.Path() == stdAnalysisPath {
		return analysisPath
	}
	return p.Path()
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
