// Package sa1017 is a copy of honnef.co/go/tools/staticcheck/sa1017 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa1017

import (
	"go/constant"

	upstream "honnef.co/go/tools/staticcheck/sa1017"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
	"honnef.co/go/tools/go/ir"
	"honnef.co/go/tools/knowledge"
)

func init() { callcheck.Install(upstream.Analyzer, rules) }

var rules = map[string]callcheck.Check{
	"os/signal.Notify": func(call *callcheck.Call) {
		arg := call.Args[knowledge.Arg("os/signal.Notify.c")]
		if isUnbufferedChannel(arg.Value) {
			arg.Invalid("the channel used with signal.Notify should be buffered")
		}
	},
}

func isUnbufferedChannel(v callcheck.Value) bool {
	// TODO(dh): this check of course misses many cases of unbuffered
	// channels, such as any in phi or sigma nodes. We'll eventually
	// replace this function.
	val := v.Value
	if ct, ok := val.(*ir.ChangeType); ok {
		val = ct.X
	}
	mk, ok := val.(*ir.MakeChan)
	if !ok {
		return false
	}
	if k, ok := mk.Size.(*ir.Const); ok && k.Value.Kind() == constant.Int {
		if v, ok := constant.Int64Val(k.Value); ok && v == 0 {
			return true
		}
	}
	return false
}
