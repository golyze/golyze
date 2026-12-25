package pattern

import (
	"cmp"
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/format"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"

	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/third_party/xtools/stdsymbols"
)

// Tester applies rules to source text, such as their examples. It keeps the
// standard library's types, which take far longer to load than an example to
// check, so use one for many rules. It is not safe for concurrent use.
type Tester struct {
	fset     *token.FileSet
	importer types.Importer
	// std maps a package name to the standard library packages that have it,
	// in the order they are tried. Nil until a source needs an import.
	std map[string][]string
	// failed is why a standard library package could not be loaded, since
	// runStd was called last.
	failed error
	// refused is why a package outside the standard library was not loaded,
	// when its cgo flags are the reason, since run was called last.
	refused error
	// stdOnly: a type that a rule names is not looked for in other packages
	// than those of the standard library. elsewhere: one would have been.
	stdOnly, elsewhere bool
	// missing are the types that the rule run last names and that do not
	// exist, as far as they mattered.
	missing []string
	// built holds what go/build read, by import path and importing directory.
	built map[[2]string]*build.Package
}

// NewTester returns a Tester that has loaded nothing.
func NewTester() *Tester {
	GOROOT()
	alignCgo()
	fset := token.NewFileSet()
	return &Tester{fset: fset, importer: importer.ForCompiler(fset, "source", nil), built: map[[2]string]*build.Package{}}
}

// Import loads a package for t.
func (t *Tester) Import(p string) (*types.Package, error) {
	if !isStd(p) {
		if err := t.checkCgo(p); err != nil {
			t.refused = err
			return nil, err
		}
		return t.importer.Import(p)
	}
	// From GOROOT and without a GOPATH: go/build takes a vendor directory above
	// the current one over the standard library, and looks in GOPATH/src for
	// what a directory of GOROOT imports from outside it.
	gopath := build.Default.GOPATH
	build.Default.GOPATH = ""
	defer func() { build.Default.GOPATH = gopath }()
	pkg, err := t.importer.(types.ImporterFrom).ImportFrom(p, filepath.Join(build.Default.GOROOT, "src"), 0)
	// A package that this build leaves out is not a failure to load one.
	var none *build.NoGoError
	if err != nil && !errors.As(err, &none) {
		t.failed = err
	}
	return pkg, err
}

// checkCgo checks the cgo flags of a package and of everything it imports
// outside the standard library, as the importer would find them.
func (t *Tester) checkCgo(p string) error {
	dir, err := filepath.Abs(".")
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var visit func(p, dir string) error
	visit = func(p, dir string) error {
		if p == "C" || p == "unsafe" {
			return nil
		}
		key := [2]string{p, dir}
		bp, ok := t.built[key]
		if !ok {
			// The importer meets the same error, before it runs cgo.
			if bp, err = build.Default.Import(p, dir, 0); err != nil {
				bp = nil
			}
			t.built[key] = bp
		}
		if bp == nil || bp.Goroot || seen[bp.Dir] {
			return nil
		}
		seen[bp.Dir] = true
		if err := load.CheckCgo(bp); err != nil {
			return err
		}
		for _, imp := range bp.Imports {
			if err := visit(imp, bp.Dir); err != nil {
				return err
			}
		}
		return nil
	}
	return visit(p, dir)
}

// GOROOT returns the directory of the standard library that examples are
// checked against. The one golyze was built with can be gone after an update
// of Go, and -trimpath leaves none: the go command's is used then, through
// go/build, which the source importer reads.
func GOROOT() string {
	findGOROOT()
	return build.Default.GOROOT
}

var findGOROOT = sync.OnceFunc(func() {
	if !isStd("fmt") {
		if out := goEnv("GOROOT"); out != "" {
			build.Default.GOROOT = out
		}
	}
})

// The go command turns cgo off when there is no C compiler and go/build does
// not, so a package such as net would fail to load where go builds it.
var alignCgo = sync.OnceFunc(func() {
	if build.Default.CgoEnabled && goEnv("CGO_ENABLED") == "0" {
		build.Default.CgoEnabled = false
	}
})

// goEnv returns a setting of the go command, or "".
func goEnv(name string) string {
	out, err := exec.Command("go", "env", name).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// runFunc applies a rule to a source text. One that it reports false for says
// nothing about the rule.
type runFunc func(src string, opts map[string]any) (result, bool, error)

// result is what a rule finds in text.
type result struct {
	text     string
	findings []Finding
	missing  []string // see Tester.missing
}

// Run applies the rule to one Go source file, checked alone as Snippet does.
// Code that does not type-check fully still runs: conditions on the parts
// without types do not hold.
func (t *Tester) Run(r *Rule, src string, opts map[string]any) ([]Finding, error) {
	s, err := t.Snippet(src)
	if err != nil {
		return nil, err
	}
	return s.Report(r, opts), nil
}

func (t *Tester) run(r *Rule, src string, opts map[string]any) (result, error) {
	// Examples name packages without importing them.
	src = goimports(withPackage(src))
	f, err := t.parse(src)
	if err != nil {
		return result{}, err
	}
	t.refused = nil
	pkg, info, _ := t.typeCheck(f)
	if t.refused != nil {
		return result{}, t.refused
	}
	found := t.report(r, f, pkg, info, opts, readText(src), unknown)
	return result{src, found, t.missing}, nil
}

// Missing lists the types that the rule run last names and that do not exist,
// as far as a condition on them decided about a match.
func (t *Tester) Missing() []string { return t.missing }

// testTypes is the Outside of a Tester. What it finds is of one type check with
// the packages that an example imports.
type testTypes struct{ *Tester }

func (t testTypes) Find(pkg *types.Package, names []string) map[string]types.Type {
	out := map[string]types.Type{}
	for _, name := range names {
		typ := lookupType(pkg, name)
		if typ == nil && strings.Contains(name, ".") {
			typ = t.imported(name)
		}
		if typ != nil {
			out[name] = typ
		}
	}
	return out
}

func (testTypes) Invalid(*types.Package, string, string) {}

// imported finds a type for a source that does not import its package.
func (t *Tester) imported(name string) types.Type {
	importPath, typ, _ := strings.CutLast(name, ".")
	if !isStd(importPath) {
		var called []string
		for _, p := range PackagesCalled(importPath) {
			if stdsymbols.Exports(p)[typ] {
				called = append(called, p)
			}
		}
		switch {
		case len(called) == 1:
			importPath = called[0]
		case len(called) > 1:
			return nil
		case t.stdOnly:
			t.elsewhere = true
			return nil
		}
	}
	pkg, err := t.Import(importPath)
	if err != nil || pkg == nil {
		return nil
	}
	if obj, ok := pkg.Scope().Lookup(typ).(*types.TypeName); ok {
		return obj.Type()
	}
	// Another Go than the installed one has it.
	t.elsewhere = t.elsewhere || stdsymbols.Exports(importPath)[typ]
	return nil
}

func readText(src string) func(string) ([]byte, error) {
	return func(string) ([]byte, error) { return []byte(src), nil }
}

// runStd is run for a source that type-checks with the standard library
// alone, and reports false for any other one: its result depends on more
// than the source and the rule. A standard library that cannot be loaded is
// an error, or every example that uses it would be left out and pass.
func (t *Tester) runStd(r *Rule, src string, opts map[string]any) (result, bool, error) {
	t.failed = nil
	src = t.addStdImports(withPackage(src))
	f, err := t.parse(src)
	if err != nil {
		return result{}, false, nil
	}
	// Checked before the type check, which would load an imported package
	// of the repository.
	for _, imp := range f.Imports {
		if p, err := strconv.Unquote(imp.Path.Value); err != nil || !isStd(p) {
			return result{}, false, nil
		}
	}
	pkg, info, ok := t.typeCheck(f)
	if t.failed != nil {
		return result{}, false, fmt.Errorf("cannot check the example: %w", t.failed)
	}
	if !ok {
		return result{}, false, nil
	}
	t.stdOnly, t.elsewhere = true, false
	defer func() { t.stdOnly = false }()
	found := t.report(r, f, pkg, info, opts, readText(src), unknown)
	res := result{src, found, t.missing}
	if t.failed != nil {
		return result{}, false, fmt.Errorf("cannot check the example: %w", t.failed)
	}
	// With the type, the rule can report it.
	if len(found) == 0 && len(res.missing) > 0 && (t.elsewhere || len(t.report(r, f, pkg, info, opts, readText(src), no)) > 0) {
		return result{}, false, nil
	}
	return res, true, nil
}

func withPackage(src string) string {
	if !HasPackageClause(src) {
		return "package p\n\n" + src
	}
	return src
}

// HasPackageClause reports whether src is more than a snippet. It parses,
// as the first word misses a package clause below a comment.
func HasPackageClause(src string) bool {
	_, err := parser.ParseFile(token.NewFileSet(), "", src, parser.PackageClauseOnly)
	return err == nil
}

func (t *Tester) parse(src string) (*ast.File, error) {
	return parser.ParseFile(t.fset, "example.go", src, parser.ParseComments)
}

// typeCheck reports false when f has an error that leaves types unknown,
// which an unused variable or import does not.
func (t *Tester) typeCheck(f *ast.File) (*types.Package, *types.Info, bool) {
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{}, Implicits: map[ast.Node]types.Object{}, Scopes: map[ast.Node]*types.Scope{},
	}
	ok := true
	conf := types.Config{Importer: t, Error: func(err error) {
		var te types.Error
		if !errors.As(err, &te) || !te.Soft {
			ok = false
		}
	}}
	pkg, _ := conf.Check("p", t.fset, []*ast.File{f}, info)
	return pkg, info, ok
}

func (t *Tester) report(r *Rule, f *ast.File, pkg *types.Package, info *types.Info, opts map[string]any, read func(string) ([]byte, error), missing truth) []Finding {
	var out []Finding
	var noFix error
	ins := inspector.New([]*ast.File{f})
	pass := &analysis.Pass{
		Analyzer:  &analysis.Analyzer{Name: "local/" + r.Name},
		Fset:      t.fset,
		Files:     []*ast.File{f},
		Pkg:       pkg,
		TypesInfo: info,
		ResultOf:  map[*analysis.Analyzer]any{inspect.Analyzer: ins, indexAnalyzer: newCallIndex(ins)},
		ReadFile:  read,
		Report: func(d analysis.Diagnostic) {
			out = append(out, Finding{Message: d.Message, pos: d.Pos, NoFix: noFix, edits: editsOf(t.fset, d)})
			noFix = nil
		},
	}
	names := newTypeNames(pkg, testTypes{t})
	r.run(&env{Pass: pass, opts: opts, types: names, missing: missing}, func(err error) { noFix = err })
	t.missing = names.unresolved
	return out
}

// addStdImports imports the standard library packages that src names without
// importing them. goimports would do the same, but it searches the current
// directory and the module cache for a name it does not know, so what it adds
// depends on more than src, and the search takes long.
func (t *Tester) addStdImports(src string) string {
	f, err := t.parse(src)
	if err != nil {
		return src
	}
	imported := map[string]bool{}
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		switch {
		case imp.Name != nil:
			imported[imp.Name.Name] = true
		// The name of math/rand/v2 is not the last part of its path.
		case isStd(p):
			if pkg, err := t.Import(p); err == nil {
				imported[pkg.Name()] = true
			}
		}
	}
	names := map[string]map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		// The parser resolves what the file declares; the rest is a package
		// or undeclared.
		if x, ok := sel.X.(*ast.Ident); ok && x.Obj == nil && !imported[x.Name] && types.Universe.Lookup(x.Name) == nil {
			if names[x.Name] == nil {
				names[x.Name] = map[string]bool{}
			}
			names[x.Name][sel.Sel.Name] = true
		}
		return true
	})
	var add strings.Builder
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if p := t.stdPackage(name, names[name]); p != "" {
			fmt.Fprintf(&add, ";import %q", p)
		}
	}
	end := t.fset.Position(f.Name.End()).Offset
	out := src[:end] + add.String() + src[end:]
	// Conditions on a node's text see the source formatted, as goimports
	// leaves it for golyze rule test.
	if b, err := format.Source([]byte(out)); err == nil {
		out = string(b)
	}
	return out
}

// stdPackage returns the standard library package of that name that exports
// every one of sels, or "".
func (t *Tester) stdPackage(name string, sels map[string]bool) string {
	if t.std == nil {
		t.std = stdPackages()
	}
	found := ""
	// A candidate that cannot be loaded says nothing once another one fits.
	before, fits := t.failed, false
	defer func() {
		if fits {
			t.failed = before
		}
	}()
next:
	for _, p := range t.std[name] {
		// A later major version only serves what no other package has.
		if found != "" && isMajorVersion(path.Base(p)) {
			continue
		}
		pkg, err := t.Import(p)
		if err != nil {
			continue
		}
		for sel := range sels {
			if !ast.IsExported(sel) || pkg.Scope().Lookup(sel) == nil {
				continue next
			}
		}
		fits = true
		// crypto/rand is preferred, as goimports does. For the others
		// goimports may take either, so neither is taken.
		if name == "rand" {
			return p
		}
		if found != "" {
			return ""
		}
		found = p
	}
	return found
}

func isMajorVersion(elem string) bool {
	v, ok := strings.CutPrefix(elem, "v")
	_, err := strconv.Atoi(v)
	return ok && err == nil
}

// stdPackages lists the importable packages of the standard library by name.
func stdPackages() map[string][]string {
	out := map[string][]string{}
	src := filepath.Join(build.Default.GOROOT, "src")
	// Some distributions make src a link, which WalkDir does not follow.
	root, err := filepath.EvalSymlinks(src)
	if err != nil || !filepath.IsAbs(src) {
		return out
	}
	_ = filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch n := d.Name(); {
			case file == root:
			case n == "cmd" || n == "internal" || n == "vendor" || n == "testdata" || n == "builtin" || strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_"):
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, filepath.Dir(file))
		if err != nil || rel == "." {
			return nil
		}
		p := filepath.ToSlash(rel)
		name := path.Base(p)
		if isMajorVersion(name) {
			name = path.Base(path.Dir(p))
		}
		if !slices.Contains(out[name], p) {
			out[name] = append(out[name], p)
		}
		return nil
	})
	for _, l := range out {
		slices.SortFunc(l, func(a, b string) int { return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b)) })
	}
	// crypto/rand first, as goimports prefers it for what they share.
	out["rand"] = []string{"crypto/rand", "math/rand/v2", "math/rand"}
	return out
}

// isStd reports whether p is a package of the standard library. Loading any
// other one can run cgo and the C compiler, so a path that
// leaves GOROOT, such as fmt/../.., is not one. An empty GOROOT has none:
// the path would be a directory of the current one.
func isStd(p string) bool {
	if !filepath.IsAbs(build.Default.GOROOT) || !fs.ValidPath(p) || p == "." {
		return false
	}
	// The go command leaves these out of the standard library, and some
	// import other modules.
	for elem := range strings.SplitSeq(p, "/") {
		if elem == "testdata" || strings.HasPrefix(elem, "_") || strings.HasPrefix(elem, ".") {
			return false
		}
	}
	// Refuses what the system reads as more than one element, such as a
	// backslash on Windows.
	local, err := filepath.Localize(p)
	if err != nil {
		return false
	}
	fi, err := os.Stat(filepath.Join(build.Default.GOROOT, "src", local))
	return err == nil && fi.IsDir()
}

// Test runs the rule's examples: every invalid one must be reported and no
// valid one, and the fix must make of an example what it says. A rule without
// both kinds fails, and so does one with a fix that no example has, since a
// test that checks nothing passes silently.
func (t *Tester) Test(r *Rule) []error {
	var errs []error
	if len(r.Invalid) == 0 || len(r.Valid) == 0 {
		errs = append(errs, fmt.Errorf("local/%s: needs at least one invalid and one valid example", r.Name))
	}
	if r.Fixable() && !slices.ContainsFunc(r.Invalid, func(ex Example) bool { return ex.Fixed != "" }) {
		errs = append(errs, fmt.Errorf("local/%s: has a fix, so it needs an invalid example with the keys code and fixed", r.Name))
	}
	return append(errs, t.examples(r, func(src string, opts map[string]any) (result, bool, error) {
		res, err := t.run(r, src, opts)
		return res, true, err
	})...)
}

// Check is Test for the examples that type-check with the standard library
// alone, and asks for none.
func (t *Tester) Check(r *Rule) []error {
	// Without its sources every example would be left out, and pass.
	if !isStd("fmt") {
		return []error{fmt.Errorf("local/%s: cannot check the examples: no standard library source in GOROOT %q", r.Name, build.Default.GOROOT)}
	}
	return t.examples(r, func(src string, opts map[string]any) (result, bool, error) {
		return t.runStd(r, src, opts)
	})
}

// examples runs each example with the rule's default options.
func (t *Tester) examples(r *Rule, run runFunc) []error {
	opts, err := r.Resolve(nil)
	if err != nil {
		return []error{err}
	}
	var errs []error
	for i, ex := range r.Invalid {
		res, ran, err := run(ex.Code, opts)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("local/%s: invalid[%d]: %v", r.Name, i, err))
		case ran && len(res.findings) == 0:
			why := ""
			if len(res.missing) > 0 {
				why = ", since golyze cannot find the type " + strings.Join(res.missing, " or ")
			}
			errs = append(errs, fmt.Errorf("local/%s: invalid[%d] is not reported%s:\n%s", r.Name, i, why, indent(ex.Code)))
		case ran && ex.Fixed != "":
			diff, err := checkFixed(ex, res, opts, run)
			if err != nil {
				diff = err.Error()
			}
			if diff != "" {
				errs = append(errs, fmt.Errorf("local/%s: invalid[%d] %s", r.Name, i, diff))
			}
		}
	}
	for i, ex := range r.Valid {
		res, ran, err := run(ex, opts)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("local/%s: valid[%d]: %v", r.Name, i, err))
		case ran && len(res.findings) > 0:
			errs = append(errs, fmt.Errorf("local/%s: valid[%d] is reported (%s):\n%s", r.Name, i, res.findings[0].Message, indent(ex)))
		}
	}
	return errs
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n    ")
}
