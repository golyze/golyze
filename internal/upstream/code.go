package upstream

import (
	"flag"
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"maps"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/packages"

	"github.com/golyze/golyze/internal/linters"
)

const lintersPath = "github.com/golyze/golyze/internal/linters"

// Code is what golyze's code says about its linters.
type Code struct {
	Linters map[string]LinterCode
	// Modules are the modules that internal/linters imports, those that no
	// linter refers to included.
	Modules []string
}

// LinterCode is what the code of one linter uses and sets.
type LinterCode struct {
	// Modules are the modules it refers to, directly or through a package of
	// golyze. A copy in CopiesDir counts as the module it was taken from.
	Modules []string
	Options []string
	Rules   []RuleCode
	// Analyzers are the names of its analyzers, those included that its rules
	// only take a result from.
	Analyzers []string
	Flags     []string // of its analyzers, under upstream's names
	// Changed are the flags that no analyzer of the linter leaves at the value
	// upstream gives them.
	Changed []string
}

// RuleCode is a rule with its options.
type RuleCode struct {
	Name    string
	Options []string
}

// ReadCode reads the linters from the code of the repository at root.
func ReadCode(root string, copies map[string]Copy) (Code, error) {
	modules, all, err := linterModules(root, lintersPath, copies)
	if err != nil {
		return Code{}, err
	}
	code := Code{Linters: map[string]LinterCode{}, Modules: all}
	for _, l := range linters.All() {
		used, ok := modules[l.Name]
		if !ok {
			return Code{}, fmt.Errorf("found no call of register for the linter %q in %s", l.Name, lintersPath)
		}
		c := LinterCode{Modules: used}
		for _, check := range l.Checks {
			rule := RuleCode{Name: check.Name}
			for _, o := range check.Options() {
				rule.Options = append(rule.Options, o.Name)
			}
			c.Options = append(c.Options, rule.Options...)
			c.Rules = append(c.Rules, rule)
		}
		c.Analyzers, c.Flags, c.Changed = analyzers(l)
		code.Linters[l.Name] = c
	}
	return code, nil
}

// analyzers returns the names of the linter's analyzers, of all their flags,
// and of the flags for LinterCode.Changed.
func analyzers(l *linters.Linter) (names, flags, changed []string) {
	unchanged := map[string]bool{}
	seen := map[*analysis.Analyzer]bool{}
	var visit func(a *analysis.Analyzer)
	visit = func(a *analysis.Analyzer) {
		if a == nil || seen[a] {
			return
		}
		seen[a] = true
		names = append(names, a.Name)
		a.Flags.VisitAll(func(f *flag.Flag) {
			unchanged[f.Name] = unchanged[f.Name] || f.Value.String() == f.DefValue
		})
		for _, r := range a.Requires {
			visit(r)
		}
	}
	for _, c := range l.Checks {
		visit(c.Analyzer)
	}
	flags = slices.Sorted(maps.Keys(unchanged))
	return names, flags, slices.DeleteFunc(slices.Clone(flags), func(name string) bool { return unchanged[name] })
}

// linterModules returns the modules each linter refers to, by the linter's
// name, and those of every import of the package at path.
func linterModules(root, path string, copies map[string]Copy) (map[string][]string, []string, error) {
	// One load for both would type-check every dependency from its source.
	graph, err := load(root, path, packages.NeedName|packages.NeedImports|packages.NeedDeps|packages.NeedModule)
	if err != nil {
		return nil, nil, err
	}
	byLinter, _, err := linterPackages(root, path)
	if err != nil {
		return nil, nil, err
	}

	byPackage := map[string]map[string]bool{}
	all := map[string]bool{}
	for path, imported := range graph.Imports {
		byPackage[path] = modulesOf(imported, copies)
		maps.Copy(all, byPackage[path])
	}
	out := map[string][]string{}
	for name, paths := range byLinter {
		used := map[string]bool{}
		for path := range paths {
			maps.Copy(used, byPackage[path])
		}
		out[name] = slices.Sorted(maps.Keys(used))
	}
	return out, slices.Sorted(maps.Keys(all)), nil
}

// linterPackages returns the paths of the packages that each linter registered
// in the package at path refers to, by the linter's name, and those that it can
// depend on without a reference: the packages that its file imports and that no
// linter refers to, such as one that only changes another when it is imported.
func linterPackages(root, path string) (named, unnamed map[string]map[string]bool, err error) {
	pkg, err := load(root, path, packages.NeedName|packages.NeedImports|packages.NeedTypes|packages.NeedTypesInfo|packages.NeedSyntax|packages.NeedExportFile)
	if err != nil {
		return nil, nil, err
	}
	r := newReferences(pkg)
	named, unnamed = map[string]map[string]bool{}, map[string]map[string]bool{}
	byFile := map[string][]string{} // linters
	referred := map[string]bool{}
	for _, call := range r.registrations {
		names := r.linterNames(call.Args[0])
		if len(names) != 1 {
			return nil, nil, fmt.Errorf("%s: cannot tell the name of the linter registered here: give register the call of a function with one Linter literal whose Name is a constant",
				pkg.Fset.PositionFor(call.Pos(), false))
		}
		name, file := names[0], pkg.Fset.PositionFor(call.Pos(), false).Filename
		named[name], unnamed[name] = r.packagesFrom(call.Args[0]), map[string]bool{}
		maps.Copy(referred, named[name])
		byFile[file] = append(byFile[file], name)
	}
	for _, f := range pkg.Syntax {
		users := byFile[pkg.Fset.PositionFor(f.Pos(), false).Filename]
		if len(users) == 0 {
			users = slices.Collect(maps.Keys(named))
		}
		for _, spec := range f.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return nil, nil, err
			}
			for _, name := range users {
				unnamed[name][imported] = !referred[imported]
			}
		}
	}
	for _, paths := range unnamed {
		maps.DeleteFunc(paths, func(_ string, alone bool) bool { return !alone })
	}
	return named, unnamed, nil
}

func load(root, path string, mode packages.LoadMode) (*packages.Package, error) {
	pkgs, err := packages.Load(&packages.Config{Dir: root, Mode: mode}, path)
	if err != nil {
		return nil, err
	}
	if len(pkgs[0].Errors) > 0 {
		return nil, fmt.Errorf("loading %s: %w", path, pkgs[0].Errors[0])
	}
	return pkgs[0], nil
}

// modulesOf returns the module of a package outside golyze. For a package of
// golyze it returns those of the packages that one imports, directly or not.
func modulesOf(p *packages.Package, copies map[string]Copy) map[string]bool {
	out := map[string]bool{}
	seen := map[*packages.Package]bool{}
	var visit func(p *packages.Package)
	visit = func(p *packages.Package) {
		switch {
		case seen[p] || p.Module == nil: // the standard library has none
			return
		case !p.Module.Main:
			out[p.Module.Path] = true
			return
		}
		seen[p] = true
		if rel, ok := strings.CutPrefix(p.PkgPath, p.Module.Path+"/"+CopiesDir+"/"); ok {
			name, _, _ := strings.Cut(rel, "/")
			if c, ok := copies[name]; ok {
				out[c.Module.Module] = true
			}
		}
		for _, imported := range p.Imports {
			visit(imported)
		}
	}
	visit(p)
	return out
}

// references is what the declarations of a package refer to by name. A method
// that is only called through an interface is not among them.
type references struct {
	pkg           *packages.Package
	uses          map[types.Object]map[types.Object]bool
	funcs         map[types.Object]*ast.FuncDecl
	registrations []*ast.CallExpr
}

func newReferences(pkg *packages.Package) *references {
	r := &references{pkg: pkg, uses: map[types.Object]map[types.Object]bool{}, funcs: map[types.Object]*ast.FuncDecl{}}
	info := pkg.TypesInfo
	for _, f := range pkg.Syntax {
		for _, decl := range f.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				r.funcs[info.Defs[decl.Name]] = decl
				r.uses[info.Defs[decl.Name]] = r.in(decl)
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					switch spec := spec.(type) {
					case *ast.ValueSpec:
						for _, name := range spec.Names {
							r.uses[info.Defs[name]] = r.in(spec)
						}
					case *ast.TypeSpec:
						r.uses[info.Defs[spec.Name]] = r.in(spec)
					}
				}
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok && r.isRegister(call) {
				r.registrations = append(r.registrations, call)
			}
			return true
		})
	}
	return r
}

// in returns the objects that n names, those of the universe left out.
func (r *references) in(n ast.Node) map[types.Object]bool {
	out := map[types.Object]bool{}
	ast.Inspect(n, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok {
			return true
		}
		obj := r.pkg.TypesInfo.Uses[id]
		if fn, ok := obj.(*types.Func); ok {
			obj = fn.Origin()
		}
		if obj != nil && obj.Pkg() != nil {
			out[obj] = true
		}
		return true
	})
	return out
}

func (r *references) isRegister(call *ast.CallExpr) bool {
	id, ok := call.Fun.(*ast.Ident)
	return ok && len(call.Args) == 1 && r.pkg.TypesInfo.Uses[id] == r.pkg.Types.Scope().Lookup("register")
}

// linterNames returns the constant names of the Linter literals in arg and, if
// arg is a call, in the function it calls.
func (r *references) linterNames(arg ast.Expr) []string {
	info := r.pkg.TypesInfo
	in := []ast.Node{arg}
	if call, ok := arg.(*ast.CallExpr); ok {
		if id, ok := call.Fun.(*ast.Ident); ok && r.funcs[info.Uses[id]] != nil {
			in = append(in, r.funcs[info.Uses[id]])
		}
	}
	linter := r.pkg.Types.Scope().Lookup("Linter")
	var names []string
	for _, n := range in {
		ast.Inspect(n, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok || !types.Identical(info.TypeOf(lit), linter.Type()) {
				return true
			}
			for _, e := range lit.Elts {
				kv, ok := e.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				if key, ok := kv.Key.(*ast.Ident); !ok || key.Name != "Name" {
					continue
				}
				if v := info.Types[kv.Value].Value; v != nil {
					names = append(names, constant.StringVal(v))
				}
			}
			return true
		})
	}
	return names
}

// packagesFrom returns the paths of the other packages that n refers to,
// directly or through declarations of this package.
func (r *references) packagesFrom(n ast.Node) map[string]bool {
	out := map[string]bool{}
	seen := map[types.Object]bool{}
	var visit func(objs map[types.Object]bool)
	visit = func(objs map[types.Object]bool) {
		for obj := range objs {
			if seen[obj] {
				continue
			}
			seen[obj] = true
			if obj.Pkg() != r.pkg.Types {
				out[obj.Pkg().Path()] = true
				continue
			}
			visit(r.uses[obj])
		}
	}
	visit(r.in(n))
	return out
}
