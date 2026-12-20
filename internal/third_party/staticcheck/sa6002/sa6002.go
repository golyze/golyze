// Package sa6002 is a copy of honnef.co/go/tools/staticcheck/sa6002 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa6002

import (
	"go/types"

	upstream "honnef.co/go/tools/staticcheck/sa6002"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
	"honnef.co/go/tools/go/types/typeutil"
	"honnef.co/go/tools/knowledge"
)

func init() { callcheck.Install(upstream.Analyzer, rules) }

var rules = map[string]callcheck.Check{
	"(*sync.Pool).Put": func(call *callcheck.Call) {
		arg := call.Args[knowledge.Arg("(*sync.Pool).Put.x")]
		typ := arg.Value.Value.Type()
		_, isSlice := typ.Underlying().(*types.Slice)
		if !typeutil.MaybePointerLike(typ) || isSlice {
			arg.Invalid("argument should be pointer-like to avoid allocations")
		}
	},
}
