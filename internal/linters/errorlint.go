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

var errorlintDocs = map[string]string{
	"errorf":     "Report fmt.Errorf calls that format an error with a verb other than %w.",
	"asserts":    "Report type assertions and type switches on errors, which miss wrapped errors.",
	"comparison": "Report comparisons of errors with == and !=, which miss wrapped errors.",
}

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
		l.Checks = append(l.Checks, &Check{Name: k, Analyzer: newErrorlintAnalyzer(k, true), Default: true, Doc: errorlintDocs[k]})
	}
	errorfMulti := true
	type allowed struct{ errors, wildcard []errorlint.AllowPair }
	allow := map[string]*allowed{"asserts": {}, "comparison": {}}
	l.Declare = func() map[string][]Option {
		out := map[string][]Option{"errorf": {option("errorf-multi", &errorfMulti)}}
		for kind, a := range allow {
			out[kind] = []Option{
				parsedOption("allowed-errors", ListType, []any{}, &a.errors, allowPairs),
				parsedOption("allowed-errors-wildcard", ListType, []any{}, &a.wildcard, allowPairs),
			}
		}
		return out
	}
	l.Apply = func() error {
		for _, c := range l.Checks {
			var opts []errorlint.Option
			if a := allow[c.Name]; a != nil {
				if len(a.errors) > 0 {
					opts = append(opts, errorlint.WithAllowedErrors(a.errors))
				}
				if len(a.wildcard) > 0 {
					opts = append(opts, errorlint.WithAllowedWildcard(a.wildcard))
				}
			}
			c.Analyzer.Run = newErrorlintAnalyzer(c.Name, errorfMulti, opts...).Run
		}
		return nil
	}
	return l
}
