// Package sa1018 is a copy of honnef.co/go/tools/staticcheck/sa1018 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa1018

import (
	"fmt"
	"go/constant"

	upstream "honnef.co/go/tools/staticcheck/sa1018"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
	"honnef.co/go/tools/go/ir"
)

func init() { callcheck.Install(upstream.Analyzer, rules) }

var rules = map[string]callcheck.Check{
	"strings.Replace": check("strings.Replace", 3),
	"bytes.Replace":   check("bytes.Replace", 3),
}

func check(name string, arg int) callcheck.Check {
	return func(call *callcheck.Call) {
		arg := call.Args[arg]
		if k, ok := arg.Value.Value.(*ir.Const); ok && k.Value.Kind() == constant.Int {
			if v, ok := constant.Int64Val(k.Value); ok && v == 0 {
				arg.Invalid(fmt.Sprintf("calling %s with n == 0 will return no results, did you mean -1?", name))
			}
		}
	}
}
