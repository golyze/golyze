// Package sa1032 is a copy of honnef.co/go/tools/staticcheck/sa1032 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa1032

import (
	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
	"honnef.co/go/tools/go/ir"
	upstream "honnef.co/go/tools/staticcheck/sa1032"
)

func init() { callcheck.Install(upstream.Analyzer, rules) }

var rules = map[string]callcheck.Check{
	"errors.Is": validateIs,
}

func validateIs(call *callcheck.Call) {
	if len(call.Args) != 2 {
		return
	}

	global := func(arg *callcheck.Argument) *ir.Global {
		v, ok := arg.Value.Value.(*ir.Load)
		if !ok {
			return nil
		}
		g, _ := v.X.(*ir.Global)
		return g
	}

	x, y := call.Args[0], call.Args[1]
	gx := global(x)
	if gx == nil {
		return
	}

	if pkgx := gx.Package().Pkg; pkgx != nil && pkgx.Path() != call.Pass.Pkg.Path() {
		// x is a global that's not in this package

		if gy := global(y); gy != nil {
			if pkgy := gy.Package().Pkg; pkgy != nil && pkgy.Path() != call.Pass.Pkg.Path() {
				// Both arguments refer to globals that aren't in this package. This can
				// genuinely happen for external tests that check that one error "is"
				// another one. net/http's external tests, for example, do
				// `errors.Is(http.ErrNotSupported, errors.ErrUnsupported)`.
				return
			}
		}

		call.Invalid("arguments have the wrong order")
	}
}
