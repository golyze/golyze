// Package sa1021 is a copy of honnef.co/go/tools/staticcheck/sa1021 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa1021

import (
	"go/types"

	upstream "honnef.co/go/tools/staticcheck/sa1021"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
	"honnef.co/go/tools/go/ir"
	"honnef.co/go/tools/knowledge"
)

func init() { callcheck.Install(upstream.Analyzer, rules) }

var rules = map[string]callcheck.Check{
	"bytes.Equal": func(call *callcheck.Call) {
		if isConvertedFrom(call.Args[knowledge.Arg("bytes.Equal.a")].Value, "net.IP") &&
			isConvertedFrom(call.Args[knowledge.Arg("bytes.Equal.b")].Value, "net.IP") {
			call.Invalid("use net.IP.Equal to compare net.IPs, not bytes.Equal")
		}
	},
}

// ConvertedFrom reports whether value v was converted from type typ.
func isConvertedFrom(v callcheck.Value, typ string) bool {
	change, ok := v.Value.(*ir.ChangeType)
	return ok && types.TypeString(types.Unalias(change.X.Type()), nil) == typ
}
