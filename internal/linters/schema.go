package linters

import (
	"fmt"
	"maps"
	"strings"
	"unicode"
)

// Schema is the JSON Schema of the values the option takes in golyze.yaml. It
// looks no deeper than the type of a map or a list.
func (o Option) Schema() map[string]any {
	var s map[string]any
	switch {
	case o.accepts != nil:
		s = maps.Clone(o.accepts)
	case o.Type == BoolType:
		s = map[string]any{"type": "boolean"}
	case o.Type == IntType:
		s = map[string]any{"type": "integer"}
	case o.Type == FloatType:
		s = map[string]any{"type": "number"}
	case o.Type == StringType:
		s = map[string]any{"type": "string"}
	case o.Type == StringsType:
		s = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	case o.Type == ListType:
		s = map[string]any{"type": "array"}
	case o.Type == MapType:
		s = map[string]any{"type": "object"}
	default:
		panic(fmt.Sprintf("option %s: unknown type %q", o.Name, o.Type))
	}
	s["default"] = o.Default
	return s
}

// NamePattern is a regular expression for the spellings of the name that the
// option takes, or "" when it takes Name only.
func (o Option) NamePattern() string {
	if !o.anyCase {
		return ""
	}
	var b strings.Builder
	b.WriteString("^")
	for _, r := range o.Name {
		switch lower, upper := unicode.ToLower(r), unicode.ToUpper(r); {
		case lower != upper:
			fmt.Fprintf(&b, "[%c%c]", lower, upper)
		case r == '-' || r == '_' || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			panic(fmt.Sprintf("option %s: unexpected %q in the name", o.Name, r))
		}
	}
	b.WriteString("$")
	return b.String()
}

// flagAccepts is the schema of the values whose text a flag of the type takes.
func flagAccepts(t OptionType) map[string]any {
	scalar := map[string]any{"type": []any{"string", "number", "boolean"}}
	list := map[string]any{"type": "array", "items": scalar}
	switch t {
	case BoolType:
		// What strconv.ParseBool reads.
		return map[string]any{"anyOf": []any{
			map[string]any{"type": "boolean"},
			map[string]any{"enum": []any{"true", "True", "TRUE", "t", "T", "1", "false", "False", "FALSE", "f", "F", "0", 1, 0}},
		}}
	case IntType:
		return map[string]any{"anyOf": []any{
			map[string]any{"type": "integer"},
			map[string]any{"type": "string", "pattern": "^[+-]?([0-9][0-9_]*|0[xX][0-9a-fA-F_]+|0[oO][0-7_]+|0[bB][01_]+)$"},
		}}
	case FloatType:
		return map[string]any{"type": []any{"number", "string"}}
	case StringType:
		return map[string]any{"anyOf": []any{scalar, list}}
	case StringsType:
		return map[string]any{"anyOf": []any{map[string]any{"type": "string"}, list}}
	}
	panic(fmt.Sprintf("flagAccepts: unsupported %q", t))
}
