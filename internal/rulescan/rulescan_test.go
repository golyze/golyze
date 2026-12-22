package rulescan

import (
	"go/importer"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ssa"

	"github.com/wadackel/golyze/internal/load"
)

const head = `package rule

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/analysis"
)

var _ *ast.File
var _ types.Type
var _ *analysis.Pass

`

const ssaHead = `package rule

import (
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/ssa"
)

`

// rules maps a package to its source and to what the scan must say of it,
// or to nothing when both cutoffs hold for the rule.
var rules = map[string]struct{ src, want string }{
	"syntax": {src: head + `func run(pass *analysis.Pass) (any, error) {
	for _, f := range pass.Files {
		ast.Inspect(f, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok {
				pass.Reportf(c.Pos(), "%s %s", pass.TypesInfo.TypeOf(c.Fun), pass.Module.GoVersion)
			}
			return true
		})
	}
	return nil, nil
}
`},
	"typeutil": {src: `package rule

import (
	"go/ast"
	"go/types"
	"reflect"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/ctrlflow"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
	"golang.org/x/tools/go/types/typeutil"
)

var Analyzer = &analysis.Analyzer{Name: "x", Doc: "x", Requires: []*analysis.Analyzer{inspect.Analyzer, ctrlflow.Analyzer}, ResultType: reflect.TypeOf(0), Run: run}

func init() { Analyzer.Flags.String("name", "", "") }

func run(pass *analysis.Pass) (any, error) {
	in := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	in.Preorder([]ast.Node{(*ast.CallExpr)(nil)}, func(n ast.Node) {
		fn := typeutil.StaticCallee(pass.TypesInfo, n.(*ast.CallExpr))
		errType := types.Universe.Lookup("error").Type().Underlying().(*types.Interface)
		if fn != nil && types.Implements(fn.Type(), errType) && fn.Pkg().Path() == "x" {
			pass.Reportf(n.Pos(), "x")
		}
	})
	return 0, nil
}
`},
	"ownscope": {src: head + `func f(pass *analysis.Pass, o types.Object) bool {
	return pass.Pkg.Scope().Lookup("X") != nil || len(pass.Pkg.Imports()) > 0 || o.Parent() == o.Pkg().Scope() || (o.Parent()) != types.Universe
}
`},
	"ssa": {src: ssaHead + `func run(pass *analysis.Pass) (any, error) {
	for _, fn := range pass.ResultOf[buildssa.Analyzer].(*buildssa.SSA).SrcFuncs {
		for _, b := range fn.Blocks {
			for _, in := range b.Instrs {
				if c, ok := in.(ssa.CallInstruction); ok && c.Common().StaticCallee().String() == "x" {
					pass.Reportf(in.Pos(), "x")
				}
			}
		}
	}
	return nil, nil
}
`},
	"positions": {src: head + `func f(pass *analysis.Pass, n ast.Node) bool {
	_ = pass.Fset.Position(n.Pos()).Line + pass.Fset.PositionFor((n.End()), false).Line
	copied := *pass
	copied.Report = nil
	_ = analysis.Pass{Analyzer: pass.Analyzer, Pkg: pass.Pkg}
	return pass.Fset.File(pass.Files[0].FileStart).Name() == "x"
}
`},
	"usesclean": {src: "package rule\n\nimport \"example.com/rules/syntax\"\n\nvar _ = rule.X\n"},

	"importscope":     {src: head + "func f(pass *analysis.Pass) any { return pass.Pkg.Imports()[0].Scope() }\n", want: "looks through pass.Pkg.Imports()[0].Scope"},
	"objectscope":     {src: head + "func f(o types.Object) any { return o.Pkg().Scope().Lookup(\"X\") }\n", want: "looks through o.Pkg().Scope"},
	"alias":           {src: head + "func f(pass *analysis.Pass) any { p := pass.Pkg; return p.Scope() }\n", want: "looks through p.Scope"},
	"parent":          {src: head + "func f(o types.Object) any { return o.Parent().Lookup(\"X\") }\n", want: "looks through o.Parent"},
	"funcscope":       {src: head + "func f(o *types.Func) any { return o.Scope().Parent() }\n", want: "looks through o.Scope"},
	"imports":         {src: head + "func f(o types.Object) int { return len(o.Pkg().Imports()) }\n", want: "looks through o.Pkg().Imports"},
	"version":         {src: head + "func f(o types.Object) bool { return o.Pkg().GoVersion() == \"go1.20\" }\n", want: "looks through o.Pkg().GoVersion"},
	"iface":           {src: head + "type scoped interface{ Scope() *types.Scope }\n\nfunc f(s scoped) any { return s.Scope() }\n", want: "looks through s.Scope"},
	"methodvalue":     {src: head + "func f(p *types.Package) any { g := p.Scope; return g() }\n", want: "looks through p.Scope"},
	"methodexpr":      {src: head + "func f(p *types.Package) any { return (*types.Package).Scope(p) }\n", want: "looks through"},
	"comparedarg":     {src: head + "func g(func() *types.Scope) bool { return true }\n\nfunc f(p *types.Package) bool { return g(p.Scope) == true }\n", want: "looks through p.Scope"},
	"comparedelement": {src: head + "func f(p *types.Package) bool { return p.Scope().Lookup(\"X\") == nil }\n", want: "looks through p.Scope"},
	"ssamember":       {src: ssaHead + "func f(fn *ssa.Function) any { return fn.Pkg.Members[\"X\"] }\n\nvar _ *analysis.Pass\nvar _ buildssa.SSA\n", want: "ssa, field Members"},
	"ssaimported":     {src: ssaHead + "func f(fn *ssa.Function) any { return fn.Prog.ImportedPackage(\"d\").Func(\"X\") }\n\nvar _ *analysis.Pass\nvar _ buildssa.SSA\n", want: "ssa.Program.ImportedPackage"},
	"objectposition":  {src: head + "func f(pass *analysis.Pass, o types.Object) any { return pass.Fset.Position(o.Pos()).Filename }\n", want: "asks for the Position"},
	"posvariable":     {src: head + "func f(pass *analysis.Pass, o types.Object) any { p := o.Pos(); return pass.Fset.File(p) }\n", want: "asks for the File"},
	"positionvalue":   {src: head + "func f(pass *analysis.Pass) any { return pass.Fset.PositionFor }\n", want: "asks for the PositionFor"},
	"passcopy":        {src: head + "func f(pass *analysis.Pass, o types.Object) any { sub := *pass; sub.Pkg = o.Pkg(); return sub.Pkg.Scope() }\n", want: "gives a Pass another package"},
	"passaddress":     {src: head + "func f(pass *analysis.Pass) any { return &(pass.Pkg) }\n", want: "gives a Pass another package"},
	"passliteral":     {src: head + "func f(o types.Object) any { return (&analysis.Pass{Pkg: o.Pkg()}).Pkg.Scope() }\n", want: "gives a Pass another package"},
	"comparedimports": {src: head + "func f(o types.Object) bool { return o.Pkg().Imports() != nil }\n", want: "looks through o.Pkg().Imports"},
	"generic":         {src: head + "func f[T interface{ Imports() []T }](p T) int { return len(p.Imports()) }\n\nvar _ = f[*types.Package]\n", want: "looks through p.Imports"},
	"eval":            {src: head + "func f(pass *analysis.Pass) { types.Eval(pass.Fset, nil, 0, \"d.X\") }\n", want: "uses go/types.Eval"},
	"config":          {src: head + "var c types.Config\n", want: "uses go/types.Config"},
	"objectfacts":     {src: head + "func f(pass *analysis.Pass) any { return pass.AllObjectFacts() }\n", want: "field AllObjectFacts"},
	"passreadfile":    {src: head + "func f(pass *analysis.Pass) { pass.ReadFile(\"go.mod\") }\n", want: "field ReadFile"},
	"dotimport":       {src: "package rule\n\nimport . \"go/types\"\n\nfunc f(p *Package) any { _, _ = Eval(nil, nil, 0, \"\"); return p.Path() }\n", want: "uses go/types.Eval"},
	"os":              {src: "package rule\n\nimport \"os\"\n\nvar _, _ = os.ReadFile(\"go.mod\")\n", want: "imports os"},
	"unsafe":          {src: "package rule\n\nimport _ \"unsafe\"\n", want: "imports unsafe"},
	"parsefile":       {src: "package rule\n\nimport \"go/parser\"\n\nvar _, _ = parser.ParseFile(nil, \"x.go\", nil, 0)\n", want: "uses go/parser.ParseFile"},
	"glob":            {src: "package rule\n\nimport \"path/filepath\"\n\nvar _, _ = filepath.Glob(\"*\")\n", want: "uses path/filepath.Glob"},
	"reflect":         {src: "package rule\n\nimport \"reflect\"\n\nfunc f(x any) any { return reflect.ValueOf(x).MethodByName(\"Scope\").Call(nil) }\n", want: "uses reflect.ValueOf"},
	"template":        {src: "package rule\n\nimport \"text/template\"\n\nvar _ template.Template\n", want: "imports text/template"},
	"typeutilimports": {src: "package rule\n\nimport \"golang.org/x/tools/go/types/typeutil\"\n\nvar _ = typeutil.Dependencies\n", want: "uses golang.org/x/tools/go/types/typeutil.Dependencies"},
	"objectpath":      {src: "package rule\n\nimport \"golang.org/x/tools/go/types/objectpath\"\n\nvar _ = objectpath.Object\n", want: "looks through pkg.Scope"},
	"useshelper":      {src: "package rule\n\nimport \"example.com/rules/os\"\n\nvar _ = rule.X\n", want: "imports os"},
	"nobody":          {src: "package rule\n\nfunc f()\n", want: "f has no body"},
}

func module(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	sum, err := os.ReadFile("../../go.sum")
	if err != nil {
		t.Fatal(err)
	}
	mod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	var requires []string
	for l := range strings.Lines(string(mod)) {
		if f := strings.Fields(l); len(f) > 1 && strings.HasPrefix(f[0], "golang.org/x/") {
			requires = append(requires, f[0]+" "+f[1])
		}
	}
	files := map[string]string{
		"go.mod": "module example.com/rules\n\ngo 1.27\n\nrequire (\n\t" + strings.Join(requires, "\n\t") + "\n)\n",
		"go.sum": string(sum),
	}
	for name, r := range rules {
		files[name+"/rule.go"] = r.src
	}
	files["syntax/x.go"] = "package rule\n\nvar X int\n"
	files["os/x.go"] = "package rule\n\nvar X int\n"
	files["nobody/x.s"] = "// a file that lets a function have no body\n"
	for name, src := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestScan(t *testing.T) {
	dir := module(t)
	for name, r := range rules {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := Scan(load.Options{Dir: dir, Patterns: []string{"./" + name}, Env: append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off")})
			if err != nil {
				t.Fatal(err)
			}
			if r.want == "" {
				if len(got) > 0 {
					t.Errorf("held: %s", strings.Join(got, "\n"))
				}
				return
			}
			if !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, r.want) }) {
				t.Errorf("got %q, want a reason with %q", got, r.want)
			}
		})
	}
}

// TestScanFails checks that a rule the scan cannot read is an error, which
// the caller takes as held.
func TestScanFails(t *testing.T) {
	dir := module(t)
	if err := os.WriteFile(filepath.Join(dir, "syntax", "bad.go"), []byte("package rule\n\nvar _ = undefined\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := Scan(load.Options{Dir: dir, Patterns: []string{"./syntax"}, Env: append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off")}); err == nil {
		t.Errorf("no error, reasons %q", got)
	}
}

// TestKnownAPI lists the ways the harmless packages lead from one package to
// another or to a file. A new version of Go or of x/tools that adds one
// fails here: decide whether a rule may use it, add it to denied when it may
// not, and then to the list.
func TestKnownAPI(t *testing.T) {
	pass := reflect.TypeFor[analysis.Pass]()
	var fields []string
	for i := range pass.NumField() {
		if f := pass.Field(i); f.IsExported() {
			fields = append(fields, f.Name)
		}
	}
	slices.Sort(fields)
	if want := strings.Fields("AllObjectFacts AllPackageFacts Analyzer ExportObjectFact ExportPackageFact Files Fset IgnoredFiles ImportObjectFact ImportPackageFact Module OtherFiles Pkg ReadFile Report ResultOf TypeErrors TypesInfo TypesSizes"); !slices.Equal(fields, want) {
		t.Errorf("fields of analysis.Pass:\n%s\nwant\n%s", strings.Join(fields, " "), strings.Join(want, " "))
	}

	for _, tc := range []struct {
		typ  reflect.Type
		want string
	}{
		{reflect.TypeFor[*ssa.Package](), "Build Const Func SetDebugMode String Type Var WriteTo Members Pkg Prog"},
		{reflect.TypeFor[*ssa.Program](), "AllPackages Build ConstValue CreatePackage FuncValue ImportedPackage LookupMethod MethodValue NewFunction Package RuntimeTypes SetNoReturn VarValue Fset MethodSets"},
	} {
		var got, fields []string
		for m := range tc.typ.Methods() {
			got = append(got, m.Name)
		}
		for f := range tc.typ.Elem().Fields() {
			if f.IsExported() {
				fields = append(fields, f.Name)
			}
		}
		slices.Sort(fields)
		if got = append(got, fields...); strings.Join(got, " ") != tc.want {
			t.Errorf("methods and fields of %v:\n%s\nwant\n%s", tc.typ, strings.Join(got, " "), tc.want)
		}
	}

	pkg, err := importer.ForCompiler(token.NewFileSet(), "source", nil).Import("go/types")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, name := range pkg.Scope().Names() {
		obj := pkg.Scope().Lookup(name)
		if !obj.Exported() {
			continue
		}
		if fn, ok := obj.(*types.Func); ok && strings.Contains(fn.Signature().String(), "go/types.Package") {
			got = append(got, name)
		}
	}
	for m := range types.NewMethodSet(types.NewPointer(pkg.Scope().Lookup("Package").Type())).Methods() {
		if m.Obj().Exported() {
			got = append(got, "Package."+m.Obj().Name())
		}
	}
	if want := strings.Fields(knownPackageAPI); !slices.Equal(got, want) {
		t.Errorf("go/types functions and methods on packages:\n%s\nwant\n%s", strings.Join(got, " "), strings.Join(want, " "))
	}
}

const knownPackageAPI = `CheckExpr Eval Id LookupFieldOrMethod LookupSelection NewChecker NewConst
NewField NewFunc NewLabel NewPackage NewParam NewPkgName NewTypeName NewVar RelativeTo
Package.Complete Package.GoVersion Package.Imports Package.MarkComplete Package.Name Package.Path
Package.Scope Package.SetImports Package.SetName Package.String`
