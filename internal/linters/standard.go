package linters

import (
	"cmp"
	"flag"
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/gordonklaus/ineffassign/pkg/ineffassign"
	"github.com/kisielk/errcheck/errcheck"

	// Faster copies of some staticcheck checks; see its README.
	_ "github.com/golyze/golyze/internal/third_party/staticcheck"
	"github.com/golyze/golyze/internal/third_party/unused"
	"github.com/golyze/golyze/internal/third_party/xtools/buildtag"
	"github.com/golyze/golyze/internal/third_party/xtools/directive"
	"github.com/golyze/golyze/internal/third_party/xtools/printf"
	"github.com/golyze/golyze/internal/third_party/xtools/stdversion"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/appends"
	"golang.org/x/tools/go/analysis/passes/asmdecl"
	"golang.org/x/tools/go/analysis/passes/assign"
	"golang.org/x/tools/go/analysis/passes/atomic"
	"golang.org/x/tools/go/analysis/passes/atomicalign"
	"golang.org/x/tools/go/analysis/passes/bools"
	"golang.org/x/tools/go/analysis/passes/cgocall"
	"golang.org/x/tools/go/analysis/passes/composite"
	"golang.org/x/tools/go/analysis/passes/copylock"
	"golang.org/x/tools/go/analysis/passes/deepequalerrors"
	"golang.org/x/tools/go/analysis/passes/defers"
	"golang.org/x/tools/go/analysis/passes/errorsas"
	"golang.org/x/tools/go/analysis/passes/fieldalignment"
	"golang.org/x/tools/go/analysis/passes/findcall"
	"golang.org/x/tools/go/analysis/passes/framepointer"
	"golang.org/x/tools/go/analysis/passes/hostport"
	"golang.org/x/tools/go/analysis/passes/httpmux"
	"golang.org/x/tools/go/analysis/passes/httpresponse"
	"golang.org/x/tools/go/analysis/passes/ifaceassert"
	"golang.org/x/tools/go/analysis/passes/inline"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/analysis/passes/loopclosure"
	"golang.org/x/tools/go/analysis/passes/lostcancel"
	"golang.org/x/tools/go/analysis/passes/nilfunc"
	"golang.org/x/tools/go/analysis/passes/nilness"
	"golang.org/x/tools/go/analysis/passes/reflectvaluecompare"
	"golang.org/x/tools/go/analysis/passes/shadow"
	"golang.org/x/tools/go/analysis/passes/shift"
	"golang.org/x/tools/go/analysis/passes/sigchanyzer"
	"golang.org/x/tools/go/analysis/passes/slog"
	"golang.org/x/tools/go/analysis/passes/sortslice"
	"golang.org/x/tools/go/analysis/passes/sqlrowserr"
	"golang.org/x/tools/go/analysis/passes/stdmethods"
	"golang.org/x/tools/go/analysis/passes/stringintconv"
	"golang.org/x/tools/go/analysis/passes/structtag"
	"golang.org/x/tools/go/analysis/passes/testinggoroutine"
	"golang.org/x/tools/go/analysis/passes/tests"
	"golang.org/x/tools/go/analysis/passes/timeformat"
	"golang.org/x/tools/go/analysis/passes/unmarshal"
	"golang.org/x/tools/go/analysis/passes/unreachable"
	"golang.org/x/tools/go/analysis/passes/unsafeptr"
	"golang.org/x/tools/go/analysis/passes/unusedresult"
	"golang.org/x/tools/go/analysis/passes/unusedwrite"
	"golang.org/x/tools/go/analysis/passes/waitgroup"
	"golang.org/x/tools/go/packages"
	"honnef.co/go/tools/analysis/lint"
	scconfig "honnef.co/go/tools/config"
	"honnef.co/go/tools/golyze/typeindex"
	"honnef.co/go/tools/quickfix"
	"honnef.co/go/tools/simple"
	"honnef.co/go/tools/staticcheck"
	"honnef.co/go/tools/stylecheck"
)

// notLocal are the default linters' checks whose diagnostics in a file
// can depend on other files of the package (see Check.Local).
var notLocal = map[string]bool{
	// Whether any file has a package comment.
	"ST1000": true,
	// Whether any file imports github.com/jessevdk/go-flags.
	"SA5008": true,
	// The body of a helper the goroutine calls, found among the files.
	"testinggoroutine": true,
	// The declaration of the address variable passed to net.Dial.
	"hostport": true,
	// The Go declarations of assembly functions.
	"asmdecl": true,
}

// Views are the analyzers whose result is made from the pass's files
// alone (driver.Options.Views).
func Views() map[*analysis.Analyzer]bool {
	return map[*analysis.Analyzer]bool{inspect.Analyzer: true, typeindex.Analyzer: true, xtoolsTypeindex: true}
}

// xtoolsTypeindex is golang.org/x/tools' typeindex analyzer, which govet's
// checks require. It is internal to x/tools, so it is found through one of
// them. staticcheck's index forwards to it, so a package is indexed once.
var xtoolsTypeindex = func() *analysis.Analyzer {
	for _, r := range inline.Analyzer.Requires {
		if r.Name == "typeindex" {
			typeindex.Share(r)
			return r
		}
	}
	panic("linters: inline no longer requires x/tools' typeindex analyzer")
}()

func init() {
	register(govetLinter())
	register(staticcheckLinter())
	register(errcheckLinter())
	register(ineffassignLinter())
	register(unusedLinter())
}

// govet's defaults are the analyzers `go vet` runs, which is also what
// golangci-lint enables by default.
func govetLinter() *Linter {
	all := []*analysis.Analyzer{
		appends.Analyzer, asmdecl.Analyzer, assign.Analyzer, atomic.Analyzer, atomicalign.Analyzer,
		bools.Analyzer, buildtag.Analyzer, cgocall.Analyzer, composite.Analyzer, copylock.Analyzer,
		deepequalerrors.Analyzer, defers.Analyzer, directive.Analyzer, errorsas.Analyzer,
		fieldalignment.Analyzer, findcall.Analyzer, framepointer.Analyzer, hostport.Analyzer,
		httpmux.Analyzer, httpresponse.Analyzer, ifaceassert.Analyzer, inline.Analyzer,
		loopclosure.Analyzer, lostcancel.Analyzer, nilfunc.Analyzer, nilness.Analyzer, printf.Analyzer,
		reflectvaluecompare.Analyzer, shadow.Analyzer, shift.Analyzer, sigchanyzer.Analyzer, slog.Analyzer,
		sortslice.Analyzer, sqlrowserr.Analyzer, stdmethods.Analyzer, stdversion.Analyzer, stringintconv.Analyzer,
		structtag.Analyzer, testinggoroutine.Analyzer, tests.Analyzer, timeformat.Analyzer,
		unmarshal.Analyzer, unreachable.Analyzer, unsafeptr.Analyzer, unusedresult.Analyzer,
		unusedwrite.Analyzer, waitgroup.Analyzer,
	}
	nonDefault := map[*analysis.Analyzer]bool{
		atomicalign.Analyzer: true, deepequalerrors.Analyzer: true, fieldalignment.Analyzer: true,
		findcall.Analyzer: true, httpmux.Analyzer: true, nilness.Analyzer: true,
		reflectvaluecompare.Analyzer: true, shadow.Analyzer: true, sortslice.Analyzer: true,
		sqlrowserr.Analyzer: true, unusedwrite.Analyzer: true,
	}
	l := &Linter{Name: "govet", Aliases: []string{"vet", "vetshadow"}, Independent: true}
	for _, a := range all {
		l.Checks = append(l.Checks, &Check{Name: a.Name, Analyzer: a, Default: !nonDefault[a], Local: !notLocal[a.Name], IgnoresGoMod: true})
	}
	l.Migrate = func(settings map[string]any) (map[string]map[string]any, error) {
		on := map[string]bool{}
		all, _ := settings["enable-all"].(bool)
		none, _ := settings["disable-all"].(bool)
		for _, c := range l.Checks {
			// golangci-lint does not have sqlrowserr, so its enable-all is without.
			on[c.Name] = all && c.Name != sqlrowserr.Analyzer.Name || (!none && c.Default)
		}
		// The list applied last wins a name in both: enable, as golangci-lint
		// reads them, except under enable-all, where it reads disable alone.
		keys := []string{"disable", "enable"}
		if all {
			keys = []string{"enable", "disable"}
		}
		for _, key := range keys {
			names, err := stringList(orEmpty(settings[key]))
			if err != nil {
				return nil, fmt.Errorf("govet: %s: %w", key, err)
			}
			for _, n := range names {
				if findCheck(l, n) == nil {
					return nil, fmt.Errorf("govet: unknown analyzer %q", n)
				}
				on[n] = key == "enable"
			}
		}
		per, _ := settings["settings"].(map[string]any)
		out := map[string]map[string]any{}
		for n, ok := range on {
			if !ok {
				continue
			}
			opts, _ := per[n].(map[string]any)
			out[n] = opts
		}
		return out, nil
	}
	l.Declare = func() map[string][]Option {
		lists := map[string]bool{"printf/funcs": true, "unusedresult/funcs": true, "unusedresult/stringmethods": true}
		out := map[string][]Option{}
		for _, c := range l.Checks {
			flags := &c.Analyzer.Flags
			flags.VisitAll(func(f *flag.Flag) {
				declare := FlagOption
				if lists[c.Name+"/"+f.Name] {
					declare = listFlagOption
				}
				out[c.Name] = append(out[c.Name], declare(f.Name, flags, f.Name))
			})
		}
		// They decide which functions printf exports as wrappers.
		uniform(out["printf"])
		out["shadow"] = append(out["shadow"], ignoreNames)
		return out
	}
	return l
}

func findCheck(l *Linter, name string) *Check {
	for _, c := range l.Checks {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// staticcheckConfig is what staticcheck's config analyzer returns. golyze
// enables checks itself, so only the per-check settings matter here.
var staticcheckConfig = scconfig.Config{
	Checks:                  []string{"all"},
	Initialisms:             scconfig.DefaultConfig.Initialisms,
	DotImportWhitelist:      scconfig.DefaultConfig.DotImportWhitelist,
	HTTPStatusCodeWhitelist: scconfig.DefaultConfig.HTTPStatusCodeWhitelist,
}

func staticcheckLinter() *Linter {
	scconfig.Analyzer.Run = func(*analysis.Pass) (any, error) { return &staticcheckConfig, nil }
	// golangci-lint's default check list for staticcheck.
	off := map[string]bool{"ST1000": true, "ST1003": true, "ST1016": true, "ST1020": true, "ST1021": true, "ST1022": true}
	l := &Linter{Name: "staticcheck", Aliases: []string{"gosimple", "stylecheck"}, Independent: true}
	for _, set := range [][]*lint.Analyzer{staticcheck.Analyzers, stylecheck.Analyzers, simple.Analyzers, quickfix.Analyzers} {
		for _, a := range set {
			// Doc is left to registration, which takes the first line of the
			// analyzer's: a.Doc.Title still has its markup.
			l.Checks = append(l.Checks, &Check{Name: a.Analyzer.Name, Analyzer: a.Analyzer, Default: !off[a.Analyzer.Name], Local: !notLocal[a.Analyzer.Name], IgnoresGoMod: true})
		}
	}
	l.Migrate = func(settings map[string]any) (map[string]map[string]any, error) {
		checks, err := stringList(orEmpty(settings["checks"]))
		if err != nil {
			return nil, fmt.Errorf("staticcheck: checks: %w", err)
		}
		out := map[string]map[string]any{}
		for _, c := range l.Checks {
			on := c.Default
			if len(checks) > 0 {
				on = staticcheckEnabled(checks, c.Name)
			}
			if on {
				out[c.Name] = map[string]any{}
			}
		}
		for key, check := range map[string]string{"initialisms": "ST1003", "dot-import-whitelist": "ST1001", "http-status-code-whitelist": "ST1013"} {
			if v, ok := settings[key]; ok && out[check] != nil {
				out[check][key] = v
			}
		}
		return out, nil
	}
	l.Declare = func() map[string][]Option {
		c := &staticcheckConfig
		return map[string][]Option{
			"SA1019": {ignoreSymbols},
			"ST1003": {option("initialisms", &c.Initialisms)},
			"ST1001": {option("dot-import-whitelist", &c.DotImportWhitelist)},
			"ST1013": {option("http-status-code-whitelist", &c.HTTPStatusCodeWhitelist)},
		}
	}
	return l
}

// AboutPrefix starts the category of a diagnostic whose message leaves out the
// full name of what it is about; the name follows (see report.Issue.About).
const AboutPrefix = "about:"

// errcheck has no analyzer upstream; this one wraps its checker.
var errcheckAnalyzer = &analysis.Analyzer{
	Name: "errcheck",
	Doc:  "checks for unchecked errors",
}

type errcheckSettings struct {
	checkBlank, checkTypeAssertions, disableDefaultExclusions, verbose bool
	excludeFunctions                                                   []string
}

var errcheckOpts errcheckSettings

func errcheckLinter() *Linter {
	errcheckAnalyzer.Run = func(pass *analysis.Pass) (any, error) {
		o := errcheckOpts
		checker := errcheck.Checker{Exclusions: errcheck.Exclusions{
			BlankAssignments:       !o.checkBlank,
			TypeAssertions:         !o.checkTypeAssertions,
			SymbolRegexpsByPackage: map[string]*regexp.Regexp{},
		}}
		if !o.disableDefaultExclusions {
			checker.Exclusions.Symbols = append(checker.Exclusions.Symbols, errcheck.DefaultExcludedSymbols...)
		}
		checker.Exclusions.Symbols = append(checker.Exclusions.Symbols, o.excludeFunctions...)
		var ends map[token.Pos]token.Pos
		// A finding names the file that a //line directive assigns, but its
		// offset is in the file as written, so each file is checked alone.
		for _, f := range pass.Files {
			res := checker.CheckPackage(&packages.Package{Fset: pass.Fset, Syntax: []*ast.File{f}, Types: pass.Pkg, TypesInfo: pass.TypesInfo}).Unique()
			tf := pass.Fset.File(f.FileStart)
			clause := pass.Fset.PositionFor(f.Pos(), true).Filename
			for _, e := range res.UncheckedErrors {
				// golangci-lint drops a finding below a directive that names a
				// file other than Go, unless the package clause is under it too.
				if name := e.Pos.Filename; filepath.Ext(name) != ".go" && name != clause {
					continue
				}
				msg, category := "Error return value is not checked", ""
				if e.FuncName != "" {
					code := cmp.Or(e.SelectorName, e.FuncName)
					if o.verbose {
						code = e.FuncName
					}
					msg = fmt.Sprintf("Error return value of `%s` is not checked", code)
					category = AboutPrefix + e.FuncName
				}
				if ends == nil {
					ends = callEnds(pass.Files)
				}
				pos := tf.Pos(e.Pos.Offset)
				pass.Report(analysis.Diagnostic{Pos: pos, End: ends[pos], Category: category, Message: msg})
			}
		}
		return nil, nil
	}
	l := &Linter{Name: "errcheck", Reporter: true}
	l.Checks = []*Check{{Name: "unchecked-error", Analyzer: errcheckAnalyzer, Default: true, Doc: "Report calls whose error result is not checked.", Local: true, IgnoresGoMod: true}}
	l.Message = func(_ *Check, msg string) string { return msg }
	l.Declare = sameOptions(l, func() []Option {
		o := &errcheckOpts
		return []Option{
			option("check-blank", &o.checkBlank),
			option("check-type-assertions", &o.checkTypeAssertions),
			option("disable-default-exclusions", &o.disableDefaultExclusions),
			option("verbose", &o.verbose),
			option("exclude-functions", &o.excludeFunctions),
		}
	})
	return l
}

// callEnds returns where the call ends for each place that errcheck reports one
// at: its opening parenthesis, or a _ that takes its error.
func callEnds(files []*ast.File) map[token.Pos]token.Pos {
	ends := map[token.Pos]token.Pos{}
	blank := func(to, from []ast.Expr) {
		for i, x := range to {
			if id, ok := x.(*ast.Ident); !ok || id.Name != "_" || len(from) != 1 && i >= len(from) {
				continue
			}
			value := from[0]
			if len(from) > 1 {
				value = from[i]
			}
			if call, ok := value.(*ast.CallExpr); ok {
				ends[x.Pos()] = call.End()
			}
		}
	}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				ends[n.Lparen] = n.End()
			case *ast.AssignStmt:
				blank(n.Lhs, n.Rhs)
			case *ast.RangeStmt:
				// An iterator that yields errors is reported at the for, or at
				// the _ that takes them.
				if call, ok := ast.Unparen(n.X).(*ast.CallExpr); ok {
					ends[n.For] = call.End()
					for _, x := range []ast.Expr{n.Key, n.Value} {
						if id, ok := x.(*ast.Ident); ok && id.Name == "_" {
							ends[id.Pos()] = call.End()
						}
					}
				}
			case *ast.ValueSpec:
				names := make([]ast.Expr, len(n.Names))
				for i, name := range n.Names {
					names[i] = name
				}
				blank(names, n.Values)
			}
			return true
		})
	}
	return ends
}

func ineffassignLinter() *Linter {
	l := &Linter{Name: "ineffassign"}
	l.Checks = []*Check{{Name: "ineffectual-assignment", Analyzer: ineffassign.Analyzer, Default: true, Local: true, IgnoresGoMod: true}}
	l.Declare = sameOptions(l, func() []Option {
		return boolFlagOptions(&ineffassign.Analyzer.Flags, map[string]string{"check-escaping-errors": "check-escaping-errors"})
	})
	return l
}

// unused reports per package with ExportedIsUsed, as golangci-lint runs
// it. The upstream analyzer reads unused.DefaultOptions, so options are
// set there; SerializedGraph.Merge is avoided because it writes a debug
// line per node to stderr.
var unusedOpts = &unused.DefaultOptions

var unusedAnalyzer = &analysis.Analyzer{
	Name:     "unused",
	Doc:      "checks for unused constants, variables, functions and types",
	Requires: []*analysis.Analyzer{unused.Analyzer.Analyzer},
	Run: func(pass *analysis.Pass) (any, error) {
		res := pass.ResultOf[unused.Analyzer.Analyzer].(unused.Result)
		used := map[string]bool{}
		for _, obj := range res.Used {
			used[fmt.Sprintf("%s %d %s", obj.Position.Filename, obj.Position.Line, obj.Name)] = true
		}
		for _, obj := range res.Unused {
			if obj.Kind == "type param" || used[fmt.Sprintf("%s %d %s", obj.Position.Filename, obj.Position.Line, obj.Name)] {
				continue
			}
			pass.Report(analysis.Diagnostic{
				Pos:     position(pass, obj.Position.Filename, obj.Position.Offset),
				Message: fmt.Sprintf("%s %s is unused", obj.Kind, obj.Name),
			})
		}
		return nil, nil
	},
}

func unusedLinter() *Linter {
	l := &Linter{Name: "unused", Reporter: true, PhysicalPos: true}
	l.Checks = []*Check{{Name: "unused-object", Analyzer: unusedAnalyzer, Default: true, IgnoresGoMod: true}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{
			option("field-writes-are-uses", &unusedOpts.FieldWritesAreUses),
			option("post-statements-are-reads", &unusedOpts.PostStatementsAreReads),
			option("exported-fields-are-used", &unusedOpts.ExportedFieldsAreUsed),
			option("parameters-are-used", &unusedOpts.ParametersAreUsed),
			option("local-variables-are-used", &unusedOpts.LocalVariablesAreUsed),
			option("generated-is-used", &unusedOpts.GeneratedIsUsed),
		}
	})
	return l
}

// StaticcheckChecks expands a golangci-lint style staticcheck check list
// ("all", "-ST1000", "SA*") into check names.
func StaticcheckChecks(list []string) map[string]bool {
	l := Get("staticcheck")
	names := make([]string, len(l.Checks))
	for i, c := range l.Checks {
		names[i] = c.Name
	}
	allowed := map[string]bool{}
	for _, check := range list {
		b := true
		if len(check) > 1 && check[0] == '-' {
			b, check = false, check[1:]
		}
		switch {
		case check == "*" || check == "all":
			for _, c := range names {
				allowed[c] = b
			}
		case strings.HasSuffix(check, "*"):
			prefix := strings.TrimSuffix(check, "*")
			isCat := strings.IndexFunc(prefix, unicode.IsNumber) == -1
			for _, a := range names {
				idx := strings.IndexFunc(a, unicode.IsNumber)
				if (isCat && idx >= 0 && a[:idx] == prefix) || (!isCat && strings.HasPrefix(a, prefix)) {
					allowed[a] = b
				}
			}
		default:
			allowed[check] = b
		}
	}
	return allowed
}

// position turns a filename and offset, as wrapped checkers report them,
// back into a token.Pos of one of the pass's files.
func position(pass *analysis.Pass, filename string, offset int) token.Pos {
	for _, f := range pass.Files {
		tf := pass.Fset.File(f.Pos())
		if tf != nil && tf.Name() == filename && offset <= tf.Size() {
			return tf.Pos(offset)
		}
	}
	for _, f := range pass.Files {
		tf := pass.Fset.File(f.Pos())
		if tf != nil && pass.Fset.PositionFor(f.Pos(), true).Filename == filename && offset <= tf.Size() {
			return tf.Pos(offset)
		}
	}
	return token.NoPos
}

func orEmpty(v any) any {
	if v == nil {
		return []string(nil)
	}
	return v
}

// staticcheckEnabled applies a staticcheck check list in order: "all",
// "*", exact names and prefix globs like "ST1*", each negated by "-".
func staticcheckEnabled(list []string, name string) bool {
	on := false
	for _, pat := range list {
		neg := strings.HasPrefix(pat, "-")
		pat = strings.TrimPrefix(pat, "-")
		match := pat == "all" || pat == "*" || pat == name
		if p, ok := strings.CutSuffix(pat, "*"); ok && strings.HasPrefix(name, p) {
			match = true
		}
		if match {
			on = !neg
		}
	}
	return on
}
