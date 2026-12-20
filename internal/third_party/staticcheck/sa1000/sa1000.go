// Package sa1000 is a copy of honnef.co/go/tools/staticcheck/sa1000 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa1000

import (
	"go/constant"
	"regexp"

	upstream "honnef.co/go/tools/staticcheck/sa1000"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
)

func init() { callcheck.Install(upstream.Analyzer, rules) }

var rules = map[string]callcheck.Check{
	"regexp.MustCompile": check,
	"regexp.Compile":     check,
	"regexp.Match":       check,
	"regexp.MatchReader": check,
	"regexp.MatchString": check,
}

func check(call *callcheck.Call) {
	arg := call.Args[0]
	if c := callcheck.ExtractConstExpectKind(arg.Value, constant.String); c != nil {
		s := constant.StringVal(c.Value)
		if _, err := regexp.Compile(s); err != nil {
			arg.Invalid(err.Error())
		}
	}
}
