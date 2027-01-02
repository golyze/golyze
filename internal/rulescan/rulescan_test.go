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

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/load"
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

// listed is the head of a package that lists the rule run.
const listed = `package rule

import (
	"os/exec"

	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{{Name: "x", Run: run}}

var _ exec.Error

`

const ssaHead = `package rule

import (
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/ssa"
)

`

// lookup is the head of a rule that looks up what names returns.
const lookup = `package rule

import (
	"go/types"

	"golang.org/x/tools/go/analysis"
)

func run(pass *analysis.Pass) (any, error) {
	for _, imp := range pass.Pkg.Imports() {
		for _, name := range names(pass, imp) {
			_ = find(imp, name)
		}
	}
	return nil, nil
}

func find(pkg *types.Package, name string) types.Object { return pkg.Scope().Lookup(name) }

`

// rules maps a package to its source and to a reason that the scan must give
// for holding it, or to what it follows for it when nothing is a reason.
var rules = map[string]struct{ src, want, follows string }{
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

	// Where a name that is looked up comes from.
	"namedconst":     {src: lookup + "const prefix = \"A\"\n\nfunc names(*analysis.Pass, *types.Package) []string { return []string{prefix + \"B\", \"C\"} }\n", follows: "AB C"},
	"namedmap":       {src: withImport("strings", lookup) + "var all = map[string]string{\"d.A\": \"no\"}\n\nfunc names(*analysis.Pass, *types.Package) (out []string) {\n\tfor k := range all {\n\t\t_, k, _ = strings.Cut(k, \".\")\n\t\tout = append(out, \"*\"+k)\n\t}\n\treturn\n}\n", follows: "* d.A no ."},
	"namedfield":     {src: lookup + "type target struct{ pkg, name string }\n\nvar targets = []target{{\"d\", \"A\"}, {name: \"B\"}}\n\nfunc names(*analysis.Pass, *types.Package) (out []string) {\n\tfor _, t := range targets {\n\t\tout = append(out, t.name)\n\t}\n\treturn out\n}\n", follows: "A B"},
	"namedobject":    {src: lookup + "func names(pass *analysis.Pass, _ *types.Package) []string { return pass.Pkg.Scope().Names() }\n", want: "with Lookup"},
	"namedjoined":    {src: lookup + "func names(*analysis.Pass, *types.Package) []string { a, b := \"A\", \"B\"; return []string{a + b} }\n", want: "with Lookup"},
	"namedupper":     {src: withImport("strings", lookup) + "func names(*analysis.Pass, *types.Package) []string { return []string{strings.ToUpper(\"a\")} }\n", want: "with Lookup"},
	"namedbytes":     {src: lookup + "func names(_ *analysis.Pass, p *types.Package) []string { return []string{string([]byte(p.Name()))} }\n", want: "with Lookup"},
	"namedappended":  {src: lookup + "func names(_ *analysis.Pass, p *types.Package) (out []string) { out = append(out, \"A\", p.Name()); return out }\n", want: "with Lookup"},
	"namedelement":   {src: lookup + "func names(_ *analysis.Pass, p *types.Package) []string { out := []string{\"A\"}; other := out; other[0] = p.Name(); return out }\n", want: "with Lookup"},
	"namedcopied":    {src: lookup + "func names(_ *analysis.Pass, p *types.Package) []string { out := []string{\"A\"}; copy(out, []string{p.Name()}); return out }\n", want: "with Lookup"},
	"namedkey":       {src: lookup + "var seen = map[string]bool{\"A\": true}\n\nfunc names(_ *analysis.Pass, p *types.Package) (out []string) {\n\tseen[p.Name()] = true\n\tfor k := range seen {\n\t\tout = append(out, k)\n\t}\n\treturn out\n}\n", want: "with Lookup"},
	"namedpointer":   {src: lookup + "func set(p *string, s string) { *p = s }\n\nfunc names(_ *analysis.Pass, p *types.Package) []string { a := \"A\"; set(&a, p.Name()); return []string{a} }\n", want: "with Lookup"},
	"namedslot":      {src: lookup + "func names(_ *analysis.Pass, p *types.Package) []string { out := []string{\"A\"}; e := &out[0]; *e = p.Name(); return out }\n", want: "with Lookup"},
	"namedslice":     {src: lookup + "func names(_ *analysis.Pass, p *types.Package) []string { all := [1]string{\"A\"}; part := all[:]; part[0] = p.Name(); return []string{all[0]} }\n", want: "with Lookup"},
	"namedset":       {src: lookup + "type options struct{ name string }\n\nfunc fill(o *options, s string) { o.name = s }\n\nfunc names(_ *analysis.Pass, p *types.Package) []string { o := options{name: \"A\"}; fill(&o, p.Name()); return []string{o.name} }\n", want: "with Lookup"},
	"namedembedded":  {src: lookup + "type list []string\n\nfunc (l *list) add(s string) { *l = append(*l, s) }\n\ntype holder struct{ list }\n\nfunc names(_ *analysis.Pass, p *types.Package) []string { h := holder{list{\"A\"}}; h.add(p.Name()); return h.list }\n", want: "with Lookup"},
	"namedfuncvalue": {src: lookup + "func names(_ *analysis.Pass, p *types.Package) []string {\n\tout := []string{\"A\"}\n\tadd := func(s []string, n string) { s[0] = n }\n\tadd(out, p.Name())\n\treturn out\n}\n", want: "with Lookup"},
	"namedcallback":  {src: lookup + "func names(_ *analysis.Pass, p *types.Package) (out []string) {\n\teach := func(f func(string)) { f(p.Name()) }\n\teach(func(s string) { out = append(out, s) })\n\treturn out\n}\n", want: "with Lookup"},
	"namediface":     {src: lookup + "type namer interface{ name() string }\n\ntype own struct{ p *types.Package }\n\nfunc (o own) name() string { return o.p.Name() }\n\nfunc names(_ *analysis.Pass, p *types.Package) []string { var n namer = own{p}; return []string{n.name()} }\n", want: "with Lookup"},
	"namedvia":       {src: lookup + "type taker interface{ take(string) []string }\n\ntype own struct{}\n\nfunc (own) take(s string) []string { return []string{s} }\n\nfunc names(_ *analysis.Pass, p *types.Package) []string { var t taker = own{}; t.take(p.Name()); return own{}.take(\"A\") }\n", want: "with Lookup"},
	"namedjson":      {src: withImport("encoding/json", lookup) + "type options struct{ Name []string }\n\nfunc names(_ *analysis.Pass, p *types.Package) []string { o := options{[]string{\"A\"}}; _ = json.Unmarshal([]byte(p.Name()), &o); return o.Name }\n", want: "with Lookup"},
	"namedflag":      {src: lookup + "var name = \"A\"\n\nfunc init() { new(analysis.Analyzer).Flags.StringVar(&name, \"name\", \"A\", \"\") }\n\nfunc names(*analysis.Pass, *types.Package) []string { return []string{name} }\n", want: "with Lookup"},
	"namedresult":    {src: lookup + "func names(_ *analysis.Pass, p *types.Package) (out []string) { out = []string{\"A\"}; defer func() { out = []string{p.Name()} }(); return out }\n", want: "with Lookup"},
	"namedany":       {src: lookup + "func names(pass *analysis.Pass, _ *types.Package) []string { return pass.ResultOf[nil].([]string) }\n", want: "with Lookup"},
	"namedgeneric":   {src: lookup + "func put[T any](s []T, v T) { s[0] = v }\n\nfunc names(_ *analysis.Pass, p *types.Package) []string { out := []string{\"A\"}; put(out, p.Name()); return out }\n", want: "with Lookup"},
	"namedvalue":     {src: head + "func f(pass *analysis.Pass, o types.Object) any { g := o.Pkg().Scope().Lookup; return g(\"X\") }\n", want: "with Lookup"},
	"itself":         {src: head + "func f(o types.Object) bool { return o.Pkg() != nil && o.Pkg().Scope().Lookup(o.Name()) == o }\n"},
	"another":        {src: head + "func f(o, p types.Object) bool { return o.Pkg().Scope().Lookup(p.Name()) == o }\n", want: "with Lookup"},

	// What the rules can run.
	"unused":      {src: listed + "func load() { _, _ = exec.Command(\"go\").Output() }\n\nfunc run(*analysis.Pass) (any, error) { return nil, nil }\n"},
	"called":      {src: listed + "func load() { _, _ = exec.Command(\"go\").Output() }\n\nfunc run(*analysis.Pass) (any, error) { load(); return nil, nil }\n", want: "uses os/exec.Command"},
	"method":      {src: listed + "type T struct{}\n\nfunc (T) String() string { b, _ := exec.Command(\"go\").Output(); return string(b) }\n\nfunc run(pass *analysis.Pass) (any, error) { pass.Reportf(1, \"%v\", T{}); return nil, nil }\n", want: "uses os/exec.Command"},
	"held":        {src: listed + "type T struct{ f F }\n\ntype F struct{}\n\nfunc (F) String() string { b, _ := exec.Command(\"go\").Output(); return string(b) }\n\nfunc run(pass *analysis.Pass) (any, error) { pass.Reportf(1, \"%v\", T{}); return nil, nil }\n", want: "uses os/exec.Command"},
	"variable":    {src: listed + "var load = func() { _, _ = exec.Command(\"go\").Output() }\n\nfunc run(*analysis.Pass) (any, error) { load(); return nil, nil }\n", want: "uses os/exec.Command"},
	"initialized": {src: listed + "var out []byte\n\nfunc init() { out, _ = exec.Command(\"go\").Output() }\n\nfunc run(*analysis.Pass) (any, error) { return out, nil }\n", want: "uses os/exec.Command"},
	"registered":  {src: listed + "var out []byte\n\nfunc load() int { out, _ = exec.Command(\"go\").Output(); return 0 }\n\nvar _ = load()\n\nfunc run(*analysis.Pass) (any, error) { return out, nil }\n", want: "uses os/exec.Command"},
	"relayed":     {src: listed + "var a, b []byte\n\nfunc init() { b = a }\n\nfunc init() { a, _ = exec.Command(\"go\").Output() }\n\nfunc run(*analysis.Pass) (any, error) { return b, nil }\n", want: "uses os/exec.Command"},
	"started":     {src: listed + "var out []byte\n\nfunc init() { out, _ = exec.Command(\"go\").Output() }\n\nfunc run(*analysis.Pass) (any, error) { return nil, nil }\n"},
	"added":       {src: listed + "func init() { Analyzers = append(Analyzers, &analysis.Analyzer{Name: \"y\", Run: other}) }\n\nfunc other(*analysis.Pass) (any, error) { return exec.Command(\"go\").Output() }\n\nfunc run(*analysis.Pass) (any, error) { return nil, nil }\n", want: "uses os/exec.Command"},
	"two":         {src: strings.Replace(lookup, "func run(", "var Analyzers = []*analysis.Analyzer{{Name: \"x\", Run: run}, {Name: \"y\", Run: other}}\n\nfunc other(pass *analysis.Pass) (any, error) { list[0] = pass.Pkg.Name(); return nil, nil }\n\nvar list = []string{\"A\"}\n\nfunc run(", 1) + "func names(*analysis.Pass, *types.Package) []string { return list }\n", want: "with Lookup"},
	"apart":       {src: strings.Replace(lookup, "func run(", "var Analyzers = []*analysis.Analyzer{{Name: \"x\", Run: run}, {Name: \"y\", Run: other}}\n\nfunc other(pass *analysis.Pass) (any, error) { l := []string{\"B\"}; l[0] = pass.Pkg.Name(); return find(pass.Pkg.Imports()[0], \"B\"), nil }\n\nfunc run(", 1) + "func names(*analysis.Pass, *types.Package) []string { return []string{\"A\"} }\n", follows: "A B"},

	"importscope":     {src: head + "func f(pass *analysis.Pass) any { return pass.Pkg.Imports()[0].Scope() }\n", want: "looks through pass.Pkg.Imports()[0].Scope"},
	"objectscope":     {src: head + "func f(o types.Object) any { return o.Pkg().Scope().Lookup(\"X\") }\n", follows: "X"},
	"alias":           {src: head + "func f(pass *analysis.Pass) any { p := pass.Pkg; return p.Scope() }\n", want: "looks through p.Scope"},
	"parent":          {src: head + "func f(o types.Object) any { return o.Parent().Lookup(\"X\") }\n", follows: "X"},
	"funcscope":       {src: head + "func f(o *types.Func) any { return o.Scope().Parent() }\n", want: "looks through o.Scope"},
	"imports":         {src: head + "func f(o types.Object) int { return len(o.Pkg().Imports()) }\n", follows: "imports"},
	"version":         {src: head + "func f(o types.Object) bool { return o.Pkg().GoVersion() == \"go1.20\" }\n", follows: "imports"},
	"iface":           {src: head + "type scoped interface{ Scope() *types.Scope }\n\nfunc f(s scoped) any { return s.Scope() }\n", want: "looks through s.Scope"},
	"methodvalue":     {src: head + "func f(p *types.Package) any { g := p.Scope; return g() }\n", want: "looks through p.Scope"},
	"methodexpr":      {src: head + "func f(p *types.Package) any { return (*types.Package).Scope(p) }\n", want: "looks through"},
	"comparedarg":     {src: head + "func g(func() *types.Scope) bool { return true }\n\nfunc f(p *types.Package) bool { return g(p.Scope) == true }\n", want: "looks through p.Scope"},
	"comparedelement": {src: head + "func f(p *types.Package) bool { return p.Scope().Lookup(\"X\") == nil }\n", follows: "X"},
	"ssamember":       {src: ssaHead + "func f(fn *ssa.Function) any { return fn.Pkg.Members[\"X\"] }\n\nvar _ *analysis.Pass\nvar _ buildssa.SSA\n", want: "ssa, field Members"},
	"ssaimported":     {src: ssaHead + "func f(fn *ssa.Function) any { return fn.Prog.ImportedPackage(\"d\").Func(\"X\") }\n\nvar _ *analysis.Pass\nvar _ buildssa.SSA\n", follows: "X imports"},
	"objectposition":  {src: head + "func f(pass *analysis.Pass, o types.Object) any { return pass.Fset.Position(o.Pos()).Filename }\n", follows: "positions"},
	"posvariable":     {src: head + "func f(pass *analysis.Pass, o types.Object) any { p := o.Pos(); return pass.Fset.File(p) }\n", follows: "positions"},
	"positionvalue":   {src: head + "func f(pass *analysis.Pass) any { return pass.Fset.PositionFor }\n", follows: "positions"},
	"ifaceposition":   {src: withImport("go/token", head) + "type positioner interface{ Position(token.Pos) token.Position }\n\nfunc f(p positioner, o types.Object) any { return p.Position(o.Pos()) }\n", follows: "positions"},
	"ifacefile":       {src: withImport("go/token", head) + "func f(p interface{ File(token.Pos) *token.File }, o types.Object) any { return p.File(o.Pos()) }\n", follows: "positions"},
	"genericposition": {src: withImport("go/token", head) + "func f[P any](p interface{ PositionFor(P, bool) token.Position }, at P) any { return p.PositionFor(at, false) }\n", follows: "positions"},
	"ifacevalue":      {src: withImport("go/token", head) + "func f(p interface{ Position(token.Pos) token.Position }) any { return p.Position }\n", follows: "positions"},
	"ifacesyntax":     {src: withImport("go/token", head) + "func f(p interface{ Position(token.Pos) token.Position }, n ast.Node) any { return p.Position(n.Pos()) }\n"},
	"otherposition":   {src: head + "func f(p interface{ Position(int) int }) any { return p.Position(1) }\n"},
	"passcopy":        {src: head + "func f(pass *analysis.Pass, o types.Object) any { sub := *pass; sub.Pkg = o.Pkg(); return sub.Pkg.Scope() }\n", want: "gives a Pass another package"},
	"passaddress":     {src: head + "func f(pass *analysis.Pass) any { return &(pass.Pkg) }\n", want: "gives a Pass another package"},
	"passliteral":     {src: head + "func f(o types.Object) any { return (&analysis.Pass{Pkg: o.Pkg()}).Pkg.Scope() }\n", want: "gives a Pass another package"},
	"comparedimports": {src: head + "func f(o types.Object) bool { return o.Pkg().Imports() != nil }\n", follows: "imports"},
	"generic":         {src: head + "func f[T interface{ Imports() []T }](p T) int { return len(p.Imports()) }\n\nvar _ = f[*types.Package]\n", want: "looks through p.Imports"},
	"eval":            {src: head + "func f(pass *analysis.Pass) { types.Eval(pass.Fset, nil, 0, \"d.X\") }\n", want: "uses go/types.Eval"},
	"config":          {src: head + "var c types.Config\n", want: "uses go/types.Config"},
	"directfact":      {src: head + "func f(pass *analysis.Pass, o types.Object) bool { return pass.ImportObjectFact(o, nil) || pass.ImportPackageFact(o.Pkg(), nil) }\n"},
	"farfact":         {src: head + "func f(pass *analysis.Pass) bool { return pass.ImportPackageFact(pass.Pkg.Imports()[0].Imports()[0], nil) }\n", follows: "imports facts"},
	"namedfact":       {src: head + "func f(pass *analysis.Pass, o types.Object) bool { return pass.ImportObjectFact(o.Pkg().Scope().Lookup(\"X\"), nil) }\n", follows: "X facts"},
	"objectfacts":     {src: head + "func f(pass *analysis.Pass) any { return pass.AllObjectFacts() }\n", follows: "imports facts"},
	"passreadfile":    {src: head + "func f(pass *analysis.Pass) { pass.ReadFile(\"go.mod\") }\n", follows: "files go.mod"},
	"dotimport":       {src: "package rule\n\nimport . \"go/types\"\n\nfunc f(p *Package) any { _, _ = Eval(nil, nil, 0, \"\"); return p.Path() }\n", want: "uses go/types.Eval"},
	"os":              {src: "package rule\n\nimport \"os\"\n\nvar Read, _ = os.ReadFile(\"go.mod\")\n", follows: "files go.mod"},
	"unsafe":          {src: "package rule\n\nimport _ \"unsafe\"\n", follows: ""},
	"parsefile":       {src: "package rule\n\nimport \"go/parser\"\n\nvar _, _ = parser.ParseFile(nil, \"x.go\", nil, 0)\n", follows: "files"},
	"opensource":      {src: "package rule\n\nimport (\n\t\"os\"\n\n\t\"golang.org/x/tools/go/analysis\"\n)\n\nfunc f(pass *analysis.Pass) ([]byte, error) { return os.ReadFile(pass.Fset.File(pass.Files[0].Pos()).Name() + \"model\") }\n\nvar _ = f\n", follows: "files"},
	"opensmod":        {src: "package rule\n\nimport \"os\"\n\nfunc f(name string) ([]byte, error) { return os.ReadFile(name + \".MOD\") }\n\nvar _, _ = f(\"go\")\n", follows: "files go.mod"},
	"opensembedded":   {src: "package rule\n\nimport (\n\t_ \"embed\"\n\t\"os\"\n)\n\n//go:embed names.txt\nvar name string\n\nvar _, _ = os.ReadFile(name)\n", follows: "files go.mod"},
	"opensmodule":     {src: "package rule\n\nimport (\n\t\"os\"\n\n\t\"golang.org/x/tools/go/analysis\"\n)\n\nfunc f(pass *analysis.Pass) ([]byte, error) { return os.ReadFile(pass.Module.GoMod) }\n\nvar _ = f\n", follows: "files go.mod"},
	"namesgomod":      {src: "package rule\n\nvar X = \"go.mod\"\n"},
	"glob":            {src: "package rule\n\nimport \"path/filepath\"\n\nvar _, _ = filepath.Glob(\"*\")\n", want: "uses path/filepath.Glob"},
	"reflect":         {src: "package rule\n\nimport \"reflect\"\n\nfunc f(x any) any { return reflect.ValueOf(x).MethodByName(\"Scope\").Call(nil) }\n", want: "uses reflect.ValueOf"},
	"template":        {src: "package rule\n\nimport \"text/template\"\n\nvar _ template.Template\n", want: "uses text/template.Template"},
	"typeutilimports": {src: "package rule\n\nimport \"golang.org/x/tools/go/types/typeutil\"\n\nvar _ = typeutil.Dependencies\n", want: "uses golang.org/x/tools/go/types/typeutil.Dependencies"},
	"objectpath":      {src: "package rule\n\nimport (\n\t\"go/types\"\n\n\t\"golang.org/x/tools/go/types/objectpath\"\n)\n\nfunc f(pkg *types.Package) { objectpath.Object(pkg, objectpath.Path(pkg.Name())) }\n", want: "with Lookup"},
	"useshelper":      {src: "package rule\n\nimport \"example.com/rules/os\"\n\nvar _ = rule.Read\n", follows: "files go.mod"},
	"matchers": {src: lookup + `type matcher interface{ match(*types.Package) bool }

type anyOf []string

func (ns anyOf) match(p *types.Package) bool {
	for _, n := range ns {
		if p.Scope().Lookup(n) != nil {
			return true
		}
	}
	return false
}

var matchers = []matcher{anyOf{"Context", "Handler"}}

func names(_ *analysis.Pass, p *types.Package) []string {
	for _, m := range matchers {
		m.match(p)
	}
	return nil
}
`, follows: "Context Handler"},
	"promoted": {src: lookup + `type base string

func (b base) in(p *types.Package) types.Object { return p.Scope().Lookup(string(b)) }

type wrapped struct{ base }

type finder interface{ in(*types.Package) types.Object }

func names(_ *analysis.Pass, p *types.Package) []string {
	finder(wrapped{"Context"}).in(p)
	return nil
}
`, follows: "Context"},
	"receiver": {src: lookup + `type byName string

func (n byName) match(p *types.Package) bool { return p.Scope().Lookup(string(n)) != nil }

func names(_ *analysis.Pass, p *types.Package) []string {
	f := byName(p.Name()).match
	f(p)
	return nil
}
`, want: "with Lookup"},
	"table": {src: lookup + `type target struct{ name, why string }

func targets() []struct{ name, why string } {
	return []struct{ name, why string }{{"Context", p}}
}

const p = "Context"

func names(*analysis.Pass, *types.Package) (out []string) {
	for _, t := range targets() {
		out = append(out, target(t).name)
	}
	return out
}
`, follows: "Context"},
	"anonymous": {src: lookup + `type target struct{ name string }

func names(_ *analysis.Pass, p *types.Package) []string { return of(struct{ name string }{p.Name()}) }

func of(t target) []string { return []string{t.name} }
`, want: "with Lookup"},
	"convertedpointer": {src: lookup + `type a struct{ name string }

type b struct{ name string }

func names(_ *analysis.Pass, p *types.Package) []string {
	x := &a{"A"}
	(*b)(x).name = p.Name()
	return []string{x.name}
}
`, want: "with Lookup"},
	"inner": {src: lookup + `func names(_ *analysis.Pass, p *types.Package) (out []string) {
	wanted := map[string]map[string]bool{"mock": {}, "stub": {}}
	wanted["mock"][p.Name()] = true
	for name := range wanted["mock"] {
		out = append(out, name)
	}
	return out
}
`, want: "with Lookup"},
	"channel": {src: lookup + `func names(_ *analysis.Pass, p *types.Package) (out []string) {
	ch := make(chan string, 1)
	ch <- p.Name()
	close(ch)
	for n := range ch {
		out = append(out, n)
	}
	return out
}
`, want: "with Lookup"},
	"elementpointer": {src: lookup + `func fix(l []string, s string) {
	e := &l[0]
	*e = s
}

func names(_ *analysis.Pass, p *types.Package) []string {
	out := []string{"A"}
	fix(out, p.Name())
	return out
}
`, want: "with Lookup"},
	"recursivetype": {src: lookup + `type trie map[rune]trie

func put[K comparable, V any](m map[K]V, k K, v V) { m[k] = v }

func names(*analysis.Pass, *types.Package) []string {
	put(trie{}, 'a', trie{})
	return []string{"Context"}
}
`, follows: "Context"},
	"embedded": {src: `package rule

import (
	_ "embed"
	"strings"

	"golang.org/x/tools/go/analysis"
)

//go:embed names.txt
var list string

func run(pass *analysis.Pass) (any, error) {
	for _, name := range strings.Fields(list) {
		pass.Pkg.Imports()[0].Scope().Lookup(name)
	}
	return nil, nil
}
`, want: "with Lookup"},
	"betweenrules": {src: `package rule

import (
	"sync/atomic"

	"golang.org/x/tools/go/analysis"
)

type cfg struct{ name string }

var shared atomic.Pointer[cfg]

var Analyzers = []*analysis.Analyzer{{Name: "x", Run: run}, {Name: "y", Run: other}}

func other(pass *analysis.Pass) (any, error) {
	shared.Store(&cfg{name: pass.Pkg.Name()})
	return nil, nil
}

func run(pass *analysis.Pass) (any, error) {
	return pass.Pkg.Imports()[0].Scope().Lookup(shared.Load().name), nil
}
`, want: "with Lookup"},
	"narrow": {src: lookup + `type named interface{ Name() string }

func names(_ *analysis.Pass, p *types.Package) []string { return []string{of(p)} }

func of(n named) string { return n.Name() }
`, want: "with Lookup"},
	"narrowgeneric": {src: lookup + `func names(_ *analysis.Pass, p *types.Package) []string { return []string{of(p)} }

func of[T interface{ Name() string }](n T) string { return n.Name() }
`, want: "with Lookup"},
	"newvalue": {src: lookup + `var name = new("Context")

func names(*analysis.Pass, *types.Package) []string { return []string{*name} }
`, follows: "Context"},
	"newname": {src: lookup + `func names(_ *analysis.Pass, p *types.Package) []string { return []string{*new(p.Name())} }
`, want: "with Lookup"},
	"methodexpression": {src: lookup + `type finder struct{}

func (finder) of(_ *types.Package, name string) []string { return []string{name} }

func names(_ *analysis.Pass, p *types.Package) []string { return finder.of(finder{}, p, p.Name()) }
`, want: "with Lookup"},
	"rangeassigned": {src: lookup + `type target struct{ name string }

func names(_ *analysis.Pass, p *types.Package) []string {
	var t target
	for _, t = range []struct{ name string }{{p.Name()}} {
	}
	return []string{t.name}
}
`, want: "with Lookup"},
	"made": {src: lookup + `type matcher interface{ match(*types.Package) }

type exact string

func (n exact) match(p *types.Package) { p.Scope().Lookup(string(n)) }

func matcherOf[T interface {
	~string
	matcher
}](n string) matcher {
	return T(n)
}

func names(_ *analysis.Pass, p *types.Package) []string {
	matcherOf[exact]("Context").match(p)
	return nil
}
`, follows: "Context"},
	"functionconstraint": {src: lookup + `func pick[F interface{ func() (string, string) }](f F) string {
	_, name := f()
	return name
}

func names(_ *analysis.Pass, p *types.Package) []string {
	return []string{pick(func() (string, string) { return "", p.Name() })}
}
`, want: "with Lookup"},
	"decoder": {src: strings.Replace(lookup, "import (\n", "import (\n\t\"encoding/json\"\n\t\"strings\"\n", 1) + `type config struct{ Names []string }

type decoder interface{ Decode(any) error }

func load(d decoder) (c config) {
	_ = d.Decode(&c)
	return c
}

func names(*analysis.Pass, *types.Package) []string {
	return load(json.NewDecoder(strings.NewReader("{}"))).Names
}
`, want: "with Lookup"},
	"decodefunction": {src: strings.Replace(lookup, "import (\n", "import (\n\t\"encoding/json\"\n", 1) + `type config struct{ Names []string }

func load(decode func([]byte, any) error) (c config) {
	_ = decode(nil, &c)
	return c
}

func names(*analysis.Pass, *types.Package) []string { return load(json.Unmarshal).Names }
`, want: "with Lookup"},
	"madeliteral": {src: lookup + `type matcher interface{ match(*types.Package) }

type list []string

func (l list) match(p *types.Package) { p.Scope().Lookup(l[0]) }

func one[S interface {
	~[]string
	matcher
}](name string) matcher {
	return S{name}
}

func names(_ *analysis.Pass, p *types.Package) []string {
	one[list](p.Name()).match(p)
	return nil
}
`, want: "with Lookup"},
	"nobody": {src: "package rule\n\nfunc f()\n", want: "f has no body"},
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
	files["embedded/names.txt"] = "Handler\n"
	files["opensembedded/names.txt"] = "go.mod"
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
	// Scan checks all that a rule imports, which takes most of its time, so the rules
	// are checked together and scanned one by one.
	all, err := read(load.Options{Dir: module(t), Patterns: []string{"./..."}, Env: append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off")})
	if err != nil {
		t.Fatal(err)
	}
	packages := map[string]*load.Package{}
	for _, p := range all.roots {
		packages[strings.TrimPrefix(p.PkgPath, "example.com/rules/")] = p
	}
	for name, r := range rules {
		t.Run(name, func(t *testing.T) {
			if packages[name] == nil {
				t.Fatal("not loaded")
			}
			res, err := all.scan([]*load.Package{packages[name]})
			if err != nil {
				t.Fatal(err)
			}
			follows, got := res.Follows, res.Held
			if r.want == "" {
				if len(got) > 0 {
					t.Errorf("held: %s", strings.Join(got, "\n"))
				}
				names := follows.Names
				for word, set := range map[string]bool{"imports": follows.Imports, "facts": follows.Facts, "positions": follows.Positions, "files": follows.Files, "go.mod": follows.GoMod} {
					if set {
						names = append(names, word)
					}
				}
				want := strings.Fields(r.follows)
				slices.Sort(names)
				slices.Sort(want)
				if !slices.Equal(names, want) {
					t.Errorf("follows %q, want %q", names, want)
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
		t.Errorf("no error, result %+v", got)
	}
}

// TestKnownAPI lists the ways the harmless packages lead from one package to
// another or to a file. A new version of Go or of x/tools that adds one
// fails here: decide whether a rule may use it, add it to denied when it may
// not, and then to the list.
func TestKnownAPI(t *testing.T) {
	pass := reflect.TypeFor[analysis.Pass]()
	var fields []string
	for f := range pass.Fields() {
		if f.IsExported() {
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

// Since Go 1.28 a Pass of golang.org/x/tools is one of the standard library.
func TestAnalysisOfTheStandardLibrary(t *testing.T) {
	pkg := types.NewPackage("go/analysis", "analysis")
	pass := types.NewNamed(types.NewTypeName(token.NoPos, pkg, "Pass", nil), types.NewStruct(nil, nil), nil)
	if !isType(types.NewPointer(pass), analysisPath, "Pass") || isType(pass, "go/types", "Pass") {
		t.Error("go/analysis is not taken for golang.org/x/tools/go/analysis")
	}
	if e := (types.Error{Msg: "file requires newer Go version go1.28 (application built with go1.27)"}); !check.ForNewerGo(e) {
		t.Errorf("%q hides nothing", e.Msg)
	}
}

// withImport adds an import to a head.
func withImport(path, head string) string {
	return strings.Replace(head, "import (\n", "import (\n\t\""+path+"\"\n", 1)
}
