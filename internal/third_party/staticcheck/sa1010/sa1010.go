// Package sa1010 is a copy of honnef.co/go/tools/staticcheck/sa1010 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa1010

import (
	"fmt"
	"go/constant"

	upstream "honnef.co/go/tools/staticcheck/sa1010"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
	"honnef.co/go/tools/go/ir"
)

func init() { callcheck.Install(upstream.Analyzer, checkRegexpFindAllRules) }

var checkRegexpFindAllRules = map[string]callcheck.Check{
	"(*regexp.Regexp).FindAll":                    RepeatZeroTimes("a FindAll method", 1),
	"(*regexp.Regexp).FindAllIndex":               RepeatZeroTimes("a FindAll method", 1),
	"(*regexp.Regexp).FindAllString":              RepeatZeroTimes("a FindAll method", 1),
	"(*regexp.Regexp).FindAllStringIndex":         RepeatZeroTimes("a FindAll method", 1),
	"(*regexp.Regexp).FindAllStringSubmatch":      RepeatZeroTimes("a FindAll method", 1),
	"(*regexp.Regexp).FindAllStringSubmatchIndex": RepeatZeroTimes("a FindAll method", 1),
	"(*regexp.Regexp).FindAllSubmatch":            RepeatZeroTimes("a FindAll method", 1),
	"(*regexp.Regexp).FindAllSubmatchIndex":       RepeatZeroTimes("a FindAll method", 1),
}

func RepeatZeroTimes(name string, arg int) callcheck.Check {
	return func(call *callcheck.Call) {
		arg := call.Args[arg]
		if k, ok := arg.Value.Value.(*ir.Const); ok && k.Value.Kind() == constant.Int {
			if v, ok := constant.Int64Val(k.Value); ok && v == 0 {
				arg.Invalid(fmt.Sprintf("calling %s with n == 0 will return no results, did you mean -1?", name))
			}
		}
	}
}
