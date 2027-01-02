package rulemod

import (
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/tools/go/packages"

	"github.com/golyze/golyze/internal/load"
)

const (
	analysisPath = "golang.org/x/tools/go/analysis"
	// Since Go 1.28 the types of analysisPath are aliases for those of this package.
	stdAnalysisPath = "go/analysis"
)

// offer is an exported way of a package to get an analyzer.
type offer struct {
	name string
	sig  *types.Signature // nil for a variable
	decl string           // how the package declares it
	// ready: it stands in Analyzers without anything that a person has to decide.
	ready bool
	fails bool // it returns an error as its second value
	// usable: one expression has the analyzer.
	usable bool
}

// expr is what stands in Analyzers. A function gets zero values as arguments,
// to start from, without those that can be missing. qualify names the packages
// that the expression needs. It is empty for one that cannot be written.
func (o offer) expr(pkg *types.Package, qualify types.Qualifier) string {
	name := qualify(pkg) + "." + o.name
	if o.sig == nil {
		return name
	}
	n := o.sig.Params().Len()
	if o.sig.Variadic() {
		n--
	}
	var args []string
	for i := range n {
		arg := zero(o.sig.Params().At(i).Type(), qualify)
		if arg == "" {
			return ""
		}
		args = append(args, arg)
	}
	return name + "(" + strings.Join(args, ", ") + ")"
}

// offers lists the analyzers that a package offers, in the order of their
// names.
func offers(pkg *types.Package) []offer {
	qualify := types.RelativeTo(pkg)
	short := func(p *types.Package) string {
		if qualify(p) == "" {
			return ""
		}
		return p.Name()
	}
	var out []offer
	scope := pkg.Scope()
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		if !obj.Exported() {
			continue
		}
		o := offer{name: name, usable: true, decl: types.ObjectString(obj, short)}
		switch obj := obj.(type) {
		case *types.Var:
			if !isAnalyzer(obj.Type()) {
				continue
			}
			o.ready = true
		case *types.Func:
			sig := obj.Signature()
			if sig.Results().Len() == 0 || !isAnalyzer(sig.Results().At(0).Type()) || sig.TypeParams().Len() > 0 {
				continue
			}
			o.sig = sig
			required := sig.Params().Len()
			if sig.Variadic() {
				required--
			}
			switch n := sig.Results().Len(); {
			case n == 1:
				o.ready = required == 0
			case n == 2 && types.Identical(sig.Results().At(1).Type(), types.Universe.Lookup("error").Type()):
				o.fails = true
			default:
				o.usable = false
			}
		default:
			continue
		}
		out = append(out, o)
	}
	return out
}

// theOne returns the analyzer that stands for the package: its only variable,
// or without one its only function that needs no arguments.
func theOne(all []offer) (offer, bool) {
	for _, variable := range []bool{true, false} {
		var found []offer
		for _, o := range all {
			if o.ready && (o.sig == nil) == variable {
				found = append(found, o)
			}
		}
		if len(found) > 0 {
			return found[0], len(found) == 1
		}
	}
	return offer{}, false
}

func isAnalyzer(t types.Type) bool {
	p, ok := types.Unalias(t).(*types.Pointer)
	if !ok {
		return false
	}
	return isNamed(p.Elem())
}

func isNamed(t types.Type) bool {
	n, ok := types.Unalias(t).(*types.Named)
	if !ok || n.Obj().Name() != "Analyzer" || n.Obj().Pkg() == nil {
		return false
	}
	path := n.Obj().Pkg().Path()
	return path == analysisPath || path == stdAnalysisPath
}

// zero writes the zero value of t, or for a pointer to a type a new one of it.
// It is empty when another module cannot write it.
func zero(t types.Type, qualify types.Qualifier) string {
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		if n, ok := types.Unalias(p.Elem()).(*types.Named); ok && canName(n) {
			if _, ok := n.Underlying().(*types.Struct); ok {
				return "&" + types.TypeString(n, qualify) + "{}"
			}
			return "new(" + types.TypeString(n, qualify) + ")"
		}
	}
	switch u := t.Underlying().(type) {
	case *types.Struct, *types.Array:
		if n, ok := types.Unalias(t).(*types.Named); ok && !canName(n) {
			return ""
		}
		return types.TypeString(t, qualify) + "{}"
	case *types.Basic:
		switch {
		case u.Info()&types.IsString != 0:
			return `""`
		case u.Info()&types.IsBoolean != 0:
			return "false"
		case u.Info()&types.IsNumeric != 0:
			return "0"
		}
	}
	return "nil"
}

// canName reports whether another module can write the name of the type.
func canName(n *types.Named) bool {
	return n.Obj().Exported() && !slices.Contains(strings.Split(n.Obj().Pkg().Path(), "/"), "internal")
}

// packagesWithAnalyzers lists the packages of the module in dir that offer an
// analyzer, by their source alone: most of them are not needed, and loading
// them could need modules that nothing else does.
func packagesWithAnalyzers(module, dir string) []string {
	files := map[string][]string{} // by their directories
	_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if e.IsDir() {
			name := e.Name()
			if p == dir {
				return nil
			}
			if name == "internal" || load.SkippedDir(name) || load.IsModuleRoot(p) {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
			files[filepath.Dir(p)] = append(files[filepath.Dir(p)], p)
		}
		return nil
	})
	var out []string
	for in, of := range files {
		rel, err := filepath.Rel(dir, in)
		if err != nil || !declaresAnalyzer(of) {
			continue
		}
		out = append(out, path.Join(module, filepath.ToSlash(rel)))
	}
	slices.Sort(out)
	return out
}

// declaresAnalyzer reports whether the files of a directory seem to declare an
// exported analyzer.
func declaresAnalyzer(files []string) bool {
	var decls []ast.Decl
	for _, file := range files {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err == nil && f.Name.Name != "main" {
			decls = append(decls, f.Decls...)
		}
	}
	is := func(e ast.Expr) bool {
		sel, ok := ast.Unparen(e).(*ast.SelectorExpr)
		return ok && sel.Sel.Name == "Analyzer" && isIdent(sel.X, "analysis")
	}
	pointer := func(e ast.Expr) bool {
		star, ok := e.(*ast.StarExpr)
		return ok && is(star.X)
	}
	// The functions that return an analyzer: a variable without a type has one
	// when it is a call of them.
	makes := map[string]bool{}
	for _, decl := range decls {
		f, ok := decl.(*ast.FuncDecl)
		if ok && f.Recv == nil && f.Type.Results != nil && pointer(f.Type.Results.List[0].Type) {
			if f.Name.IsExported() {
				return true
			}
			makes[f.Name.Name] = true
		}
	}
	for _, decl := range decls {
		d, ok := decl.(*ast.GenDecl)
		if !ok || d.Tok != token.VAR {
			continue
		}
		for _, spec := range d.Specs {
			v := spec.(*ast.ValueSpec)
			if !v.Names[0].IsExported() {
				continue
			}
			if pointer(v.Type) {
				return true
			}
			for _, value := range v.Values {
				switch value := value.(type) {
				case *ast.UnaryExpr:
					if lit, ok := value.X.(*ast.CompositeLit); ok && is(lit.Type) {
						return true
					}
				case *ast.CallExpr:
					if id, ok := value.Fun.(*ast.Ident); ok && makes[id.Name] {
						return true
					}
				case *ast.SelectorExpr:
					// The analyzer of another value or package, as in the
					// checks of staticcheck.
					if value.Sel.Name == "Analyzer" {
						return true
					}
				}
			}
		}
	}
	return false
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

// names finds the Name of analyzers in their source.
type names struct {
	pkgs loaded
	seen seenObjects
	// load loads the packages that the search leads to, and returns what it can.
	load func(paths []string) loaded
}

type seenObjects map[types.Object]bool

// fetch loads the packages of the analyzers that an expression names, all at
// once, since each load runs the go command.
func (n *names) fetch(pkg *packages.Package, e ast.Expr) {
	var missing []string
	ast.Inspect(e, func(node ast.Node) bool {
		id, ok := node.(*ast.Ident)
		if !ok {
			return true
		}
		obj := pkg.TypesInfo.Uses[id]
		if !ofPackage(obj) || !hasAnalyzers(obj) {
			return true
		}
		path := obj.Pkg().Path()
		if _, asked := n.pkgs[path]; !asked {
			n.pkgs[path] = nil
			missing = append(missing, path)
		}
		return true
	})
	if len(missing) > 0 {
		maps.Copy(n.pkgs, n.load(missing))
	}
}

// hasAnalyzers reports whether an object is an analyzer or a list of them, or a
// function that returns one.
func hasAnalyzers(obj types.Object) bool {
	t := obj.Type()
	if sig, ok := t.(*types.Signature); ok {
		if sig.Results().Len() == 0 {
			return false
		}
		t = sig.Results().At(0).Type()
	}
	if list, ok := t.Underlying().(*types.Slice); ok {
		t = list.Elem()
	}
	return isAnalyzer(t) || isNamed(t)
}

// of returns the names that the analyzers of an expression in pkg can have, as
// far as the source of the loaded packages shows. An empty one stands for a name
// that it does not show.
func (n *names) of(pkg *packages.Package, e ast.Expr) []string {
	// Most analyzers show their name in their own package, and name others only as
	// what they require.
	if found := n.shown(pkg, e); len(found) > 0 {
		return found
	}
	n.fetch(pkg, e)
	return n.shown(pkg, e)
}

// shown is of with the packages loaded so far.
func (n *names) shown(pkg *packages.Package, e ast.Expr) []string {
	var out []string
	ast.Inspect(e, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.CompositeLit:
			t := pkg.TypesInfo.TypeOf(node)
			if !isAnalyzer(t) && !isNamed(t) {
				return true
			}
			for i, el := range node.Elts {
				value := el
				if kv, ok := el.(*ast.KeyValueExpr); ok {
					if !isIdent(kv.Key, "Name") {
						continue
					}
					value = kv.Value
				} else if i > 0 { // Name is the first field
					break
				}
				name := ""
				if v := pkg.TypesInfo.Types[value].Value; v != nil && v.Kind() == constant.String {
					name = constant.StringVal(v)
				}
				out = append(out, name)
			}
			// Requires names other analyzers.
			return false
		case *ast.AssignStmt:
			// A copy that gets another name: neither can be told to be the one.
			for _, left := range node.Lhs {
				if sel, ok := left.(*ast.SelectorExpr); ok && sel.Sel.Name == "Name" {
					if t := pkg.TypesInfo.TypeOf(sel.X); isAnalyzer(t) || isNamed(t) {
						out = append(out, "")
					}
				}
			}
		case *ast.Ident:
			out = append(out, n.object(pkg.TypesInfo.Uses[node])...)
		}
		return true
	})
	slices.Sort(out)
	return slices.Compact(out)
}

// object follows a variable of a package to its initial value, and a function
// to its body. Methods are left out: more than one can have the name.
func (n *names) object(obj types.Object) []string {
	if !ofPackage(obj) || n.seen[obj] {
		return nil
	}
	pkg := n.pkgs[obj.Pkg().Path()]
	if pkg == nil {
		return nil
	}
	n.seen[obj] = true
	// What another package imported comes from export data, so a declaration
	// is found by its name.
	value, f := declaration(pkg, obj.Name())
	switch {
	case value != nil:
		return n.of(pkg, value)
	case f != nil && f.Body != nil:
		return n.of(pkg, &ast.FuncLit{Type: f.Type, Body: f.Body})
	}
	return nil
}
