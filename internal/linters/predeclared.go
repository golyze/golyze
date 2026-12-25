package linters

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/nishanths/predeclared/passes/predeclared"
)

func init() { register(predeclaredLinter()) }

func predeclaredLinter() *Linter {
	a := predeclared.Analyzer
	// pkglevel is always off and the mode starts as the shadow mode, as
	// golangci-lint sets them; the analyzer keeps them in package state.
	g6SetFlags(a, map[string]any{"ignore": "", "q": false, "pkglevel": false, "mode": "s"})
	l := &Linter{Name: "predeclared"}
	l.Checks = []*Check{{Name: "shadows-predeclared", Analyzer: a, Default: true}}
	l.Declare = sameOptions(l, func() []Option {
		// Not listFlagOption, which refuses a number or a boolean alone: true is a
		// predeclared identifier.
		ignore := FlagOption("ignore", &a.Flags, "ignore")
		ignore.Type, ignore.Default = StringsType, []string{}
		setIgnore := ignore.Set
		ignore.accepts = map[string]any{"anyOf": []any{
			map[string]any{"type": []any{"string", "number", "boolean"}},
			map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		}}
		ignore.Set = func(v any) error {
			if _, ok := v.([]any); ok {
				if _, err := stringList(v); err != nil {
					return err
				}
			}
			return setIgnore(v)
		}
		// The flag adds to the modes it holds, so "shadow" stays on.
		mode := FlagOption("mode", &a.Flags, "mode")
		mode.Type, mode.Default, mode.accepts = StringsType, []string{"shadow"}, nil
		mode.Set = func(v any) error {
			flags, err := predeclaredModes(v)
			if err != nil {
				return err
			}
			return a.Flags.Set("mode", cmp.Or(flags, "s"))
		}
		return append(boolFlagOptions(&a.Flags, map[string]string{"qualified-name": "q"}), ignore, mode)
	})
	return l
}

// predeclaredModes turns the `mode` option into the value of the flag.
func predeclaredModes(v any) (string, error) {
	modes, err := stringList(v)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	for _, m := range modes {
		switch m {
		case "declare":
			sb.WriteString("d")
		case "shadow":
			sb.WriteString("s")
		default:
			return "", fmt.Errorf("unsupported mode %q", m)
		}
	}
	return sb.String(), nil
}
