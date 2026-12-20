// Package sa1015 is a copy of honnef.co/go/tools/staticcheck/sa1015 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa1015

import (
	"go/token"
	"go/version"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
	upstream "honnef.co/go/tools/staticcheck/sa1015"

	"honnef.co/go/tools/analysis/code"
	"honnef.co/go/tools/analysis/report"
	"honnef.co/go/tools/go/ir"
	"honnef.co/go/tools/go/ir/irutil"

	"golang.org/x/tools/go/analysis"
)

func init() {
	callcheck.Want("time.Tick")
	upstream.Analyzer.Requires = append(upstream.Analyzer.Requires, callcheck.Index)
	upstream.Analyzer.Run = run
}

func run(pass *analysis.Pass) (any, error) {
	// golyze: only the functions that call time.Tick.
	for _, fn := range callcheck.Callers(pass, "time.Tick") {
		if fn.Pos() == token.NoPos || version.Compare(code.StdlibVersion(pass, fn), "go1.23") >= 0 {
			// Beginning with Go 1.23, the GC is able to collect unreferenced, unclosed
			// tickers, which makes time.Tick safe(r) to use.
			//
			// When we don't have a valid position, we err on the side of false negatives.
			// This shouldn't actually lead to any false negatives, as no functions
			// without valid positions (such as the synthesized init function) should be
			// able to use time.Tick.
			continue
		}

		if code.IsMainLike(pass) || code.IsInTest(pass, fn) {
			continue
		}
		for _, block := range fn.Blocks {
			for _, ins := range block.Instrs {
				call, ok := ins.(*ir.Call)
				if !ok || !irutil.IsCallTo(call.Common(), "time.Tick") {
					continue
				}
				if !irutil.Terminates(call.Parent()) {
					continue
				}
				report.Report(pass, call, "using time.Tick leaks the underlying ticker, consider using it only in endless functions, tests and the main package, and use time.NewTicker here")
			}
		}
	}
	return nil, nil
}
