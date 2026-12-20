package linters

import (
	"fmt"

	"codeberg.org/polyfloyd/go-errorlint/errorlint"
	"golang.org/x/tools/go/analysis"
)

func init() { register(errorlintLinter()) }

// errorlint's analyzer runs its three sub-checks from one pass, selected
// by flags; golyze makes each one a check by running the analyzer with only
// that flag on. The names differ so the analyzers stay distinct.
var errorlintKinds = []string{"errorf", "asserts", "comparison"}

func newErrorlintAnalyzer(kind string, errorfMulti bool, opts ...errorlint.Option) *analysis.Analyzer {
	a := errorlint.NewAnalyzer(opts...)
	for _, k := range errorlintKinds {
		if err := a.Flags.Set(k, flagValue(k == kind)); err != nil {
			panic(err)
		}
	}
	if err := a.Flags.Set("errorf-multi", flagValue(errorfMulti)); err != nil {
		panic(err)
	}
	a.Name = "errorlint-" + kind
	return a
}

func allowPairs(v any) ([]errorlint.AllowPair, error) {
	list, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("want a list of {err, fun} maps")
	}
	var out []errorlint.AllowPair
	for _, e := range list {
		m, ok := e.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("want a list of {err, fun} maps")
		}
		var p errorlint.AllowPair
		for k, v := range m {
			s, err := stringOpt(v)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", k, err)
			}
			switch k {
			case "err":
				p.Err = s
			case "fun":
				p.Fun = s
			default:
				return nil, fmt.Errorf("unknown key %q", k)
			}
		}
		out = append(out, p)
	}
	return out, nil
}

func errorlintLinter() *Linter {
	l := &Linter{Name: "errorlint", Message: func(_ *Check, msg string) string { return msg }}
	for _, k := range errorlintKinds {
		l.Checks = append(l.Checks, &Check{Name: k, Analyzer: newErrorlintAnalyzer(k, true), Default: true})
	}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			c := findCheck(l, name)
			if c == nil {
				return fmt.Errorf("errorlint: unknown check %q", name)
			}
			var errorfMulti = true
			var eopts []errorlint.Option
			dst := map[string]any{}
			if name == "errorf" {
				dst["errorf-multi"] = &errorfMulti
			} else {
				dst["allowed-errors"] = new(any)
				dst["allowed-errors-wildcard"] = new(any)
			}
			rest := map[string]any{}
			for k, v := range o {
				switch k {
				case "allowed-errors", "allowed-errors-wildcard":
					if name == "errorf" {
						return unknownOption(k, "errorlint/%s: unknown option %q", name, k)
					}
					pairs, err := allowPairs(v)
					if err != nil {
						return fmt.Errorf("errorlint/%s: option %q: %w", name, k, err)
					}
					if len(pairs) == 0 {
						continue
					}
					if k == "allowed-errors" {
						eopts = append(eopts, errorlint.WithAllowedErrors(pairs))
					} else {
						eopts = append(eopts, errorlint.WithAllowedWildcard(pairs))
					}
				default:
					rest[k] = v
				}
			}
			delete(dst, "allowed-errors")
			delete(dst, "allowed-errors-wildcard")
			if err := setOptions("errorlint/"+name, rest, dst); err != nil {
				return err
			}
			c.Analyzer.Run = newErrorlintAnalyzer(name, errorfMulti, eopts...).Run
		}
		return nil
	}
	return l
}
