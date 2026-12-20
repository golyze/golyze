// Package sa1028 is a copy of honnef.co/go/tools/staticcheck/sa1028 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa1028

import (
	"fmt"
	"go/types"

	upstream "honnef.co/go/tools/staticcheck/sa1028"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
	"honnef.co/go/tools/go/ir"
)

func init() { callcheck.Install(upstream.Analyzer, rules) }

var rules = map[string]callcheck.Check{
	"sort.Slice":         check,
	"sort.SliceIsSorted": check,
	"sort.SliceStable":   check,
}

func check(call *callcheck.Call) {
	c := call.Instr.Common().StaticCallee()
	arg := call.Args[0]

	T := arg.Value.Value.Type().Underlying()
	switch T.(type) {
	case *types.Interface:
		// we don't know.
		// TODO(dh): if the value is a phi node we can look at its edges
		if k, ok := arg.Value.Value.(*ir.Const); ok && k.Value == nil {
			// literal nil, e.g. sort.Sort(nil, ...)
			arg.Invalid(fmt.Sprintf("cannot call %s on nil literal", c))
		}
	case *types.Slice:
		// this is fine
	default:
		// this is not fine
		arg.Invalid(fmt.Sprintf("%s must only be called on slices, was called on %s", c, T))
	}
}
