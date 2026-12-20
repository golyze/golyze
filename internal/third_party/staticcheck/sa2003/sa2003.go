// Package sa2003 is a copy of honnef.co/go/tools/staticcheck/sa2003 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa2003

import (
	"fmt"
	"go/types"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
	upstream "honnef.co/go/tools/staticcheck/sa2003"

	"honnef.co/go/tools/analysis/report"
	"honnef.co/go/tools/go/ir"
	"honnef.co/go/tools/go/ir/irutil"

	"golang.org/x/tools/go/analysis"
)

func init() {
	callcheck.Want("(*sync.Mutex).Lock", "(*sync.RWMutex).RLock")
	upstream.Analyzer.Requires = append(upstream.Analyzer.Requires, callcheck.Index)
	upstream.Analyzer.Run = run
}

func run(pass *analysis.Pass) (any, error) {
	// golyze: only the functions that call (*sync.Mutex).Lock or (*sync.RWMutex).RLock.
	for _, fn := range callcheck.Callers(pass, "(*sync.Mutex).Lock", "(*sync.RWMutex).RLock") {
		for _, block := range fn.Blocks {
			instrs := block.Instrs
			if len(instrs) < 2 {
				continue
			}
			for i, ins := range instrs[:len(instrs)-1] {
				call, ok := ins.(*ir.Call)
				if !ok {
					continue
				}
				if !irutil.IsCallToAny(call.Common(), "(*sync.Mutex).Lock", "(*sync.RWMutex).RLock") {
					continue
				}
				nins, ok := instrs[i+1].(*ir.Defer)
				if !ok {
					continue
				}
				if !irutil.IsCallToAny(&nins.Call, "(*sync.Mutex).Lock", "(*sync.RWMutex).RLock") {
					continue
				}
				if call.Common().Args[0] != nins.Call.Args[0] {
					continue
				}
				name := shortCallName(call.Common())
				alt := ""
				switch name {
				case "Lock":
					alt = "Unlock"
				case "RLock":
					alt = "RUnlock"
				}
				report.Report(pass, nins, fmt.Sprintf("deferring %s right after having locked already; did you mean to defer %s?", name, alt))
			}
		}
	}
	return nil, nil
}

func shortCallName(call *ir.CallCommon) string {
	if call.IsInvoke() {
		return ""
	}
	switch v := call.Value.(type) {
	case *ir.Function:
		fn, ok := v.Object().(*types.Func)
		if !ok {
			return ""
		}
		return fn.Name()
	case *ir.Builtin:
		return v.Name()
	}
	return ""
}
