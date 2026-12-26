package linters

import (
	"flag"
	"fmt"
	"go/token"

	// Faster copies of some staticcheck checks; see its README.
	_ "github.com/golyze/golyze/internal/third_party/staticcheck"
	"github.com/golyze/golyze/internal/third_party/unused"
	"github.com/golyze/golyze/internal/third_party/xtools/buildtag"
	"github.com/golyze/golyze/internal/third_party/xtools/directive"
	"github.com/golyze/golyze/internal/third_party/xtools/nilness"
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
	register(unusedLinter())
}

// govet has the analyzers of golang.org/x/tools that golangci-lint offers under
// this name. Those of `go vet` are among them.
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
	l := &Linter{Name: "govet", Aliases: []string{"vet", "vetshadow"}, Independent: true}
	for _, a := range all {
		l.Checks = append(l.Checks, &Check{Name: a.Name, Analyzer: a, Local: !notLocal[a.Name], IgnoresGoMod: true})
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
	l := &Linter{Name: "staticcheck", Aliases: []string{"gosimple", "stylecheck"}, Independent: true}
	for _, set := range [][]*lint.Analyzer{staticcheck.Analyzers, stylecheck.Analyzers, simple.Analyzers, quickfix.Analyzers} {
		for _, a := range set {
			// Doc is left to registration, which takes the first line of the
			// analyzer's: a.Doc.Title still has its markup.
			l.Checks = append(l.Checks, &Check{Name: a.Analyzer.Name, Analyzer: a.Analyzer, Local: !notLocal[a.Analyzer.Name], IgnoresGoMod: true})
		}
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
	l.Checks = []*Check{{Name: "unused-object", Analyzer: unusedAnalyzer, IgnoresGoMod: true}}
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
