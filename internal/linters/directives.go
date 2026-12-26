package linters

import (
	"golang.org/x/tools/go/analysis"
	"honnef.co/go/tools/analysis/facts/directives"
	"honnef.co/go/tools/analysis/lint"
)

// staticcheck's directives analyzer finds the `//lint:` comments, which only
// unused looks at, for U1000. golyze does not honor them, and finding them took
// longer than all of staticcheck's checks on opentelemetry-go's generated files.
func init() {
	directives.Analyzer.Run = func(*analysis.Pass) (any, error) { return []lint.Directive(nil), nil }
}
