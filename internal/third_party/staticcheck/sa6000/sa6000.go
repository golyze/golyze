// Package sa6000 is a copy of honnef.co/go/tools/staticcheck/sa6000 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa6000

import (
	"fmt"

	upstream "honnef.co/go/tools/staticcheck/sa6000"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
	"honnef.co/go/tools/go/ir"
	"honnef.co/go/tools/go/ir/irutil"
)

func init() { callcheck.Install(upstream.Analyzer, rules) }

var rules = map[string]callcheck.Check{
	"regexp.Match":       check("regexp.Match"),
	"regexp.MatchReader": check("regexp.MatchReader"),
	"regexp.MatchString": check("regexp.MatchString"),
}

func check(name string) callcheck.Check {
	return func(call *callcheck.Call) {
		if callcheck.ExtractConst(call.Args[0].Value) == nil {
			return
		}
		if !isInLoop(call.Instr.Block()) {
			return
		}
		call.Invalid(fmt.Sprintf("calling %s in a loop has poor performance, consider using regexp.Compile", name))
	}
}

func isInLoop(b *ir.BasicBlock) bool {
	sets := irutil.FindLoops(b.Parent())
	for _, set := range sets {
		if set.Has(b) {
			return true
		}
	}
	return false
}
