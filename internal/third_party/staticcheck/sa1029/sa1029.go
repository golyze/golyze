// Package sa1029 is a copy of honnef.co/go/tools/staticcheck/sa1029 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa1029

import (
	"fmt"
	"go/types"

	upstream "honnef.co/go/tools/staticcheck/sa1029"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
)

func init() { callcheck.Install(upstream.Analyzer, checkWithValueKeyRules) }

var checkWithValueKeyRules = map[string]callcheck.Check{
	"context.WithValue": checkWithValueKey,
}

func checkWithValueKey(call *callcheck.Call) {
	arg := call.Args[1]
	T := arg.Value.Value.Type()
	if typ, ok := types.Unalias(T).(*types.Basic); ok {
		if _, ok := T.(*types.Alias); ok {
			arg.Invalid(
				fmt.Sprintf("should not use built-in type %s (via alias %s) as key for value; define your own type to avoid collisions", typ, types.TypeString(T, types.RelativeTo(call.Pass.Pkg))))
		} else {
			arg.Invalid(
				fmt.Sprintf("should not use built-in type %s as key for value; define your own type to avoid collisions", typ))
		}
	}
	// TODO(dh): we should probably flag all anonymous structs, as they all risk collisions
	if s, ok := T.(*types.Struct); ok && s.NumFields() == 0 {
		arg.Invalid("should not use empty anonymous struct as key for value; define your own type to avoid collisions")
	} else if !types.Comparable(T) {
		arg.Invalid(fmt.Sprintf("keys used with context.WithValue must be comparable, but type %s is not comparable", T))
	}
}
