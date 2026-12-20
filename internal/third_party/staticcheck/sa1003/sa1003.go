// Package sa1003 is a copy of honnef.co/go/tools/staticcheck/sa1003 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa1003

import (
	"fmt"
	"go/types"
	"go/version"

	upstream "honnef.co/go/tools/staticcheck/sa1003"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
	"honnef.co/go/tools/analysis/code"
	"honnef.co/go/tools/knowledge"

	"golang.org/x/tools/go/analysis"
)

func init() { callcheck.Install(upstream.Analyzer, checkEncodingBinaryRules) }

var checkEncodingBinaryRules = map[string]callcheck.Check{
	"encoding/binary.Write": func(call *callcheck.Call) {
		arg := call.Args[knowledge.Arg("encoding/binary.Write.data")]
		if !CanBinaryMarshal(call.Pass, call.Parent, arg.Value) {
			arg.Invalid(fmt.Sprintf("value of type %s cannot be used with binary.Write", arg.Value.Value.Type()))
		}
	},
}

func CanBinaryMarshal(pass *analysis.Pass, node code.Positioner, v callcheck.Value) bool {
	typ := v.Value.Type().Underlying()
	if ttyp, ok := typ.(*types.Pointer); ok {
		typ = ttyp.Elem().Underlying()
	}
	if ttyp, ok := types.Unalias(typ).(interface {
		Elem() types.Type
	}); ok {
		if _, ok := ttyp.(*types.Pointer); !ok {
			typ = ttyp.Elem()
		}
	}

	return validEncodingBinaryType(pass, node, typ)
}

func validEncodingBinaryType(pass *analysis.Pass, node code.Positioner, typ types.Type) bool {
	typ = typ.Underlying()
	switch typ := typ.(type) {
	case *types.Basic:
		switch typ.Kind() {
		case types.Uint8, types.Uint16, types.Uint32, types.Uint64,
			types.Int8, types.Int16, types.Int32, types.Int64,
			types.Float32, types.Float64, types.Complex64, types.Complex128, types.Invalid:
			return true
		case types.Bool:
			return version.Compare(code.StdlibVersion(pass, node), "go1.8") >= 0
		}
		return false
	case *types.Struct:
		n := typ.NumFields()
		for i := range n {
			if !validEncodingBinaryType(pass, node, typ.Field(i).Type()) {
				return false
			}
		}
		return true
	case *types.Array:
		return validEncodingBinaryType(pass, node, typ.Elem())
	case *types.Interface:
		// we can't determine if it's a valid type or not
		return true
	}
	return false
}
