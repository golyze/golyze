package linters

import (
	"regexp"

	"github.com/kulti/thelper/pkg/analyzer"
	"golang.org/x/tools/go/analysis"
)

func init() { register(thelperLinter()) }

// thelperKinds names the helper kinds by the type of the parameter the
// upstream messages print and the prefix of the check names.
var thelperKinds = map[string]string{"*testing.T": "t", "*testing.F": "f", "*testing.B": "b", "testing.TB": "tb"}

var (
	thelperFirst = regexp.MustCompile(`^parameter (\S+) should be the first or after context\.Context$`)
	thelperName  = regexp.MustCompile(`^parameter (\S+) should have name \S+$`)
	thelperBegin = regexp.MustCompile(`^test helper function should start from (\w+)\.Helper\(\)$`)
)

// thelperCheck is the check a thelper message belongs to, such as "t_first".
func thelperCheck(msg string) string {
	if m := thelperFirst.FindStringSubmatch(msg); m != nil {
		return thelperKinds[m[1]] + "_first"
	}
	if m := thelperName.FindStringSubmatch(msg); m != nil {
		return thelperKinds[m[1]] + "_name"
	}
	if m := thelperBegin.FindStringSubmatch(msg); m != nil {
		return m[1] + "_begin"
	}
	return ""
}

func thelperLinter() *Linter {
	base := splitBase(analyzer.NewAnalyzer())
	l := &Linter{Name: "thelper", Message: identityMessage}
	for _, kind := range []string{"t", "f", "b", "tb"} {
		for _, what := range []string{"begin", "first", "name"} {
			name := kind + "_" + what
			a := splitView(base, "thelper_"+name, "thelper "+name, func(d analysis.Diagnostic) bool { return thelperCheck(d.Message) == name })
			l.Checks = append(l.Checks, &Check{Name: name, Analyzer: a, Default: true,
				Doc: "test helpers: " + what + " check for " + kind})
		}
	}
	return l
}
