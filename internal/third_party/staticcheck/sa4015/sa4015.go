// Package sa4015 is a copy of honnef.co/go/tools/staticcheck/sa4015 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa4015

import (
	"fmt"
	"go/types"

	upstream "honnef.co/go/tools/staticcheck/sa4015"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
	"honnef.co/go/tools/go/ir"
	"honnef.co/go/tools/go/ir/irutil"
	"honnef.co/go/tools/go/types/typeutil"
)

func init() { callcheck.Install(upstream.Analyzer, checkMathIntRules) }

var checkMathIntRules = map[string]callcheck.Check{
	"math.Ceil":  pointlessIntMath,
	"math.Floor": pointlessIntMath,
	"math.IsNaN": pointlessIntMath,
	"math.Trunc": pointlessIntMath,
	"math.IsInf": pointlessIntMath,
}

func pointlessIntMath(call *callcheck.Call) {
	if ConvertedFromInt(call.Args[0].Value) {
		call.Invalid(fmt.Sprintf("calling %s on a converted integer is pointless", irutil.CallName(call.Instr.Common())))
	}
}

func ConvertedFromInt(v callcheck.Value) bool {
	conv, ok := v.Value.(*ir.Convert)
	if !ok {
		return false
	}
	return typeutil.NewTypeSet(conv.X.Type()).All(func(t *types.Term) bool {
		b, ok := t.Type().Underlying().(*types.Basic)
		return ok && b.Info()&types.IsInteger != 0
	})
}
