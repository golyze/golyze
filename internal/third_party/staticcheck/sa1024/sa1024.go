// Package sa1024 is a copy of honnef.co/go/tools/staticcheck/sa1024 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa1024

import (
	"go/constant"
	"sort"

	upstream "honnef.co/go/tools/staticcheck/sa1024"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
)

func init() { callcheck.Install(upstream.Analyzer, rules) }

var rules = map[string]callcheck.Check{
	"strings.Trim":      check,
	"strings.TrimLeft":  check,
	"strings.TrimRight": check,
}

func check(call *callcheck.Call) {
	arg := call.Args[1]
	if !isUniqueStringCutset(arg.Value) {
		const MsgNonUniqueCutset = "cutset contains duplicate characters"
		arg.Invalid(MsgNonUniqueCutset)
	}
}

func isUniqueStringCutset(v callcheck.Value) bool {
	if c := callcheck.ExtractConstExpectKind(v, constant.String); c != nil {
		s := constant.StringVal(c.Value)
		rs := runeSlice(s)
		if len(rs) < 2 {
			return true
		}
		sort.Sort(rs)
		for i, r := range rs[1:] {
			if rs[i] == r {
				return false
			}
		}
	}
	return true
}

type runeSlice []rune

func (rs runeSlice) Len() int               { return len(rs) }
func (rs runeSlice) Less(i int, j int) bool { return rs[i] < rs[j] }
func (rs runeSlice) Swap(i int, j int)      { rs[i], rs[j] = rs[j], rs[i] }
