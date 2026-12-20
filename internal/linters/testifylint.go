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

// testifylintOptions are the options each checker takes; the value is the
// type of the option.
var testifylintOptions = map[string]map[string]string{
	"bool-compare":            {"ignore-custom-types": "bool"},
	"expected-actual":         {"pattern": "string"},
	"formatter":               {"check-format-string": "bool", "require-f-funcs": "bool", "require-string-msg": "bool"},
	"go-require":              {"ignore-http-handlers": "bool"},
	"require-error":           {"fn-pattern": "string"},
	"suite-extra-assert-call": {"mode": "string"},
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
	l := &Linter{Name: "testifylint", Message: identityMessage}
	for _, name := range testifylintCheckers {
		view := splitView(base, "testifylint_"+name, "testifylint "+name, func(d analysis.Diagnostic) bool { return d.Category == name })
		l.Checks = append(l.Checks, &Check{Name: name, Analyzer: view, Default: name != "suite-thelper", Doc: "testifylint: " + name + " checker"})
	}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			known := testifylintOptions[name]
			for k, v := range o {
				kind, ok := known[k]
				if !ok {
					return unknownOption(k, "testifylint/%s: unknown option %q", name, k)
				}
				var s string
				var err error
				if kind == "bool" {
					var b bool
					if b, err = boolOpt(v); err == nil {
						s = boolString(b)
					}
				} else if s, err = stringOpt(v); err == nil && s == "" {
					continue // golangci-lint leaves an empty string at the default
				}
				if err == nil {
					err = a.Flags.Set(name+"."+k, s)
				}
				if err != nil {
					return fmt.Errorf("testifylint/%s: option %q: %w", name, k, err)
				}
			}
		}
		return nil
	}
	return l
}
