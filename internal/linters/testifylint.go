package linters

import (
	"fmt"

	"github.com/Antonboom/testifylint/analyzer"
	"golang.org/x/tools/go/analysis"
)

func init() { register(testifylintLinter()) }

// testifylintCheckers are testifylint's checkers in its priority order; the
// last one is off in golangci-lint by default.
var testifylintCheckers = []string{
	"float-compare", "bool-compare", "empty", "negative-positive", "compares", "contains", "error-nil",
	"nil-compare", "error-is-as", "encoded-compare", "expected-actual", "len", "equal-values", "regexp",
	"suite-extra-assert-call", "suite-dont-use-pkg", "useless-assert", "formatter",
	"blank-import", "go-require", "require-error", "suite-broken-parallel", "suite-method-signature",
	"suite-subtest-run", "suite-thelper",
}

// testifylintOptions are the options each checker takes, which upstream has
// as the flags <checker>.<option>.
var testifylintOptions = map[string][]string{
	"bool-compare":            {"ignore-custom-types"},
	"expected-actual":         {"pattern"},
	"formatter":               {"check-format-string", "require-f-funcs", "require-string-msg"},
	"go-require":              {"ignore-http-handlers"},
	"require-error":           {"fn-pattern"},
	"suite-extra-assert-call": {"mode"},
}

func testifylintLinter() *Linter {
	a := analyzer.New()
	set := func(flag, v string) {
		if err := a.Flags.Set(flag, v); err != nil {
			panic(fmt.Sprintf("testifylint: %s: %v", flag, err))
		}
	}
	// One run with every checker, split by the checker each diagnostic names.
	// A call matched by two regular checkers is reported by the first one in
	// priority order only, as upstream does.
	set("enable-all", "true")
	// golangci-lint passes the zero value of this setting, not the analyzer's default.
	set("formatter.require-string-msg", "false")
	base := splitBase(a)
	l := &Linter{Name: "testifylint", Message: identityMessage, NamesCheck: true}
	for _, name := range testifylintCheckers {
		view := splitView(base, "testifylint_"+name, "testifylint "+name, func(d analysis.Diagnostic) bool { return d.Category == name })
		l.Checks = append(l.Checks, &Check{Name: name, Analyzer: view, Default: name != "suite-thelper", Doc: "testifylint: " + name + " checker"})
	}
	l.Declare = func() map[string][]Option {
		out := map[string][]Option{}
		for name, options := range testifylintOptions {
			for _, k := range options {
				o := FlagOption(k, &a.Flags, name+"."+k)
				set := o.Set
				o.accepts = nil
				o.Set = func(v any) error {
					if o.Type == BoolType {
						if _, err := boolOpt(v); err != nil {
							return err
						}
						return set(v)
					}
					s, err := stringOpt(v)
					if err != nil || s == "" {
						return err // golangci-lint leaves an empty string at the default
					}
					return set(s)
				}
				out[name] = append(out[name], o)
			}
		}
		return out
	}
	return l
}
