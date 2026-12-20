// Package sa4012 is a copy of honnef.co/go/tools/staticcheck/sa4012 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa4012

import (
	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
	"honnef.co/go/tools/analysis/report"
	"honnef.co/go/tools/go/ir"
	"honnef.co/go/tools/go/ir/irutil"
	upstream "honnef.co/go/tools/staticcheck/sa4012"

	"golang.org/x/tools/go/analysis"
)

func init() {
	callcheck.Want("math.NaN")
	upstream.Analyzer.Requires = append(upstream.Analyzer.Requires, callcheck.Index)
	upstream.Analyzer.Run = run
}

func run(pass *analysis.Pass) (any, error) {
	isNaN := func(v ir.Value) bool {
		call, ok := v.(*ir.Call)
		if !ok {
			return false
		}
		return irutil.IsCallTo(call.Common(), "math.NaN")
	}
	// golyze: only the functions that call math.NaN.
	for _, fn := range callcheck.Callers(pass, "math.NaN") {
		for _, block := range fn.Blocks {
			for _, ins := range block.Instrs {
				ins, ok := ins.(*ir.BinOp)
				if !ok {
					continue
				}
				if isNaN(irutil.Flatten(ins.X)) || isNaN(irutil.Flatten(ins.Y)) {
					report.Report(pass, ins, "no value is equal to NaN, not even NaN itself")
				}
			}
		}
	}
	return nil, nil
}
