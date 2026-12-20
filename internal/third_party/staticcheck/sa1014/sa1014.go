// Package sa1014 is a copy of honnef.co/go/tools/staticcheck/sa1014 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa1014

import (
	"fmt"
	"go/types"

	upstream "honnef.co/go/tools/staticcheck/sa1014"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
)

func init() { callcheck.Install(upstream.Analyzer, checkUnmarshalPointerRules) }

var checkUnmarshalPointerRules = map[string]callcheck.Check{
	"encoding/xml.Unmarshal":                unmarshalPointer("xml.Unmarshal", 1),
	"(*encoding/xml.Decoder).Decode":        unmarshalPointer("Decode", 0),
	"(*encoding/xml.Decoder).DecodeElement": unmarshalPointer("DecodeElement", 0),
	"encoding/json.Unmarshal":               unmarshalPointer("json.Unmarshal", 1),
	"(*encoding/json.Decoder).Decode":       unmarshalPointer("Decode", 0),
}

func unmarshalPointer(name string, arg int) callcheck.Check {
	return func(call *callcheck.Call) {
		if !Pointer(call.Args[arg].Value) {
			call.Args[arg].Invalid(fmt.Sprintf("%s expects to unmarshal into a pointer, but the provided value is not a pointer", name))
		}
	}
}

func Pointer(v callcheck.Value) bool {
	switch v.Value.Type().Underlying().(type) {
	case *types.Pointer, *types.Interface:
		return true
	}
	return false
}
