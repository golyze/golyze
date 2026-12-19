package linters

import (
	"fmt"
	"strconv"

	"github.com/nishanths/exhaustive/passes/enumerated"
	"github.com/nishanths/exhaustive/passes/exhaustive"
)

func init() { register(exhaustiveLinter()) }

func exhaustiveLinter() *Linter {
	// golangci-lint leaves generated files to its own exclusions.
	mustSetFlag(exhaustive.Analyzer, "g", "true")
	l := &Linter{Name: "exhaustive"}
	l.Checks = []*Check{{
		Name: "non-exhaustive", Analyzer: exhaustive.Analyzer, Default: true,
		Doc: "Report switches and map literals that miss enum members.",
	}}
	l.Configure = func(opts map[string]map[string]any) error {
		return configureChecks(l, opts, func(c *Check, o map[string]any) error {
			rest := map[string]any{}
			for k, v := range o {
				switch k {
				case "only-types", "ignore-types", "ignore-constants":
					list, err := stringList(v)
					if err != nil {
						return fmt.Errorf("%s: option %q: %v", c.ID(), k, err)
					}
					// These upstream flags may repeat, one value each.
					flag := map[string]string{"only-types": "typeonly", "ignore-types": "typeignore", "ignore-constants": "constignore"}[k]
					for _, s := range list {
						if err := exhaustive.Analyzer.Flags.Set(flag, s); err != nil {
							return fmt.Errorf("%s: option %q: %v", c.ID(), k, err)
						}
					}
				case "package-scope-only", "only-iota-constants", "disregard-constants-bitwise":
					b, err := boolOpt(v)
					if err != nil {
						return fmt.Errorf("%s: option %q: %v", c.ID(), k, err)
					}
					flag := map[string]string{"package-scope-only": "p", "only-iota-constants": "i", "disregard-constants-bitwise": "B"}[k]
					if err := enumerated.Analyzer.Flags.Set(flag, strconv.FormatBool(b)); err != nil {
						return fmt.Errorf("%s: option %q: %v", c.ID(), k, err)
					}
				default:
					rest[k] = v
				}
			}
			return setAnalyzerFlags(c.ID(), exhaustive.Analyzer, rest, map[string]string{
				"check":                        "check",
				"explicit-exhaustive":          "e",
				"default-signifies-exhaustive": "d",
				"default-case-required":        "defrequire",
				"case-nil-required":            "casenil",
			})
		})
	}
	return l
}
