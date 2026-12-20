package linters

import (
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
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			id := "predeclared/" + name
			for k, v := range o {
				var err error
				switch k {
				case "ignore":
					err = g6FlagOptions(id, a, map[string]any{k: v}, map[string]string{k: "ignore"})
				case "qualified-name":
					err = g6FlagOptions(id, a, map[string]any{k: v}, map[string]string{k: "q"})
				case "mode":
					var modes []string
					if modes, err = stringList(v); err != nil {
						break
					}
					var sb strings.Builder
					for _, m := range modes {
						switch m {
						case "declare":
							sb.WriteString("d")
						case "shadow":
							sb.WriteString("s")
						default:
							return fmt.Errorf("%s: option %q: unsupported mode %q", id, k, m)
						}
					}
					mode := sb.String()
					if mode == "" {
						mode = "s"
					}
					err = a.Flags.Set("mode", mode)
				default:
					return unknownOption(k, "%s: unknown option %q", id, k)
				}
				if err != nil {
					return fmt.Errorf("%s: option %q: %w", id, k, err)
				}
			}
		}
		return nil
	}
	return l
}
