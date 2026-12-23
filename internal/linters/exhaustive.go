package linters

import (
	"github.com/nishanths/exhaustive/passes/enumerated"
	"github.com/nishanths/exhaustive/passes/exhaustive"
)

func init() { register(exhaustiveLinter()) }

func exhaustiveLinter() *Linter {
	flags := &exhaustive.Analyzer.Flags
	// golangci-lint leaves generated files to its own exclusions.
	mustSetFlag(exhaustive.Analyzer, "g", "true")
	readsComments("exhaustive", exhaustive.Analyzer)
	l := &Linter{Name: "exhaustive"}
	l.Checks = []*Check{{
		Name: "non-exhaustive", Analyzer: exhaustive.Analyzer, Default: true,
		Doc: "Report switches and map literals that miss enum members.",
	}}
	// These upstream flags may repeat, one value each.
	repeated := func(name, flag string) Option {
		o := FlagOption(name, flags, flag)
		o.Type, o.Default, o.accepts = StringsType, []string{}, nil
		o.Set = func(v any) error {
			list, err := stringList(v)
			if err != nil {
				return err
			}
			for _, s := range list {
				if err := flags.Set(flag, s); err != nil {
					return err
				}
			}
			return nil
		}
		return o
	}
	l.Declare = sameOptions(l, func() []Option {
		opts := []Option{
			listFlagOption("check", flags, "check"),
			repeated("only-types", "typeonly"),
			repeated("ignore-types", "typeignore"),
			repeated("ignore-constants", "constignore"),
		}
		opts = append(opts, flagOptions(flags, map[string]string{
			"explicit-exhaustive":          "e",
			"default-signifies-exhaustive": "d",
			"default-case-required":        "defrequire",
			"case-nil-required":            "casenil",
		})...)
		// These decide which facts a package exports.
		return append(opts, uniform(boolFlagOptions(&enumerated.Analyzer.Flags, map[string]string{
			"package-scope-only":          "p",
			"only-iota-constants":         "i",
			"disregard-constants-bitwise": "B",
		}))...)
	})
	return l
}
