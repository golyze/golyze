// Package sa1011 is a copy of honnef.co/go/tools/staticcheck/sa1011 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa1011

import (
	"go/constant"
	"unicode/utf8"

	upstream "honnef.co/go/tools/staticcheck/sa1011"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
)

func init() { callcheck.Install(upstream.Analyzer, checkUTF8CutsetRules) }

var checkUTF8CutsetRules = map[string]callcheck.Check{
	"strings.IndexAny":     check,
	"strings.LastIndexAny": check,
	"strings.ContainsAny":  check,
	"strings.Trim":         check,
	"strings.TrimLeft":     check,
	"strings.TrimRight":    check,
}

func check(call *callcheck.Call) {
	arg := call.Args[1]
	if c := callcheck.ExtractConstExpectKind(arg.Value, constant.String); c != nil {
		s := constant.StringVal(c.Value)
		if !utf8.ValidString(s) {
			arg.Invalid("argument is not a valid UTF-8 encoded string")
		}
	}
}
