// Package sa1002 is a copy of honnef.co/go/tools/staticcheck/sa1002 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa1002

import (
	"go/constant"
	"strings"
	"time"

	upstream "honnef.co/go/tools/staticcheck/sa1002"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
	"honnef.co/go/tools/knowledge"
)

func init() { callcheck.Install(upstream.Analyzer, rules) }

var rules = map[string]callcheck.Check{
	"time.Parse": func(call *callcheck.Call) {
		arg := call.Args[knowledge.Arg("time.Parse.layout")]
		if c := callcheck.ExtractConstExpectKind(arg.Value, constant.String); c != nil {
			s := constant.StringVal(c.Value)
			s = strings.Replace(s, "_", " ", -1)
			s = strings.Replace(s, "Z", "-", -1)
			_, err := time.Parse(s, s)
			if err != nil {
				arg.Invalid(err.Error())
			}
		}
	},
}
