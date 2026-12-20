// Package sa1007 is a copy of honnef.co/go/tools/staticcheck/sa1007 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa1007

import (
	"fmt"
	"go/constant"
	"net/url"

	upstream "honnef.co/go/tools/staticcheck/sa1007"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
	"honnef.co/go/tools/knowledge"
)

func init() { callcheck.Install(upstream.Analyzer, rules) }

var rules = map[string]callcheck.Check{
	"net/url.Parse": func(call *callcheck.Call) {
		arg := call.Args[knowledge.Arg("net/url.Parse.rawurl")]
		if c := callcheck.ExtractConstExpectKind(arg.Value, constant.String); c != nil {
			s := constant.StringVal(c.Value)
			_, err := url.Parse(s)
			if err != nil {
				arg.Invalid(fmt.Sprintf("%q is not a valid URL: %s", s, err))
			}
		}
	},
}
