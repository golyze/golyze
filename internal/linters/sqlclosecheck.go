package linters

import "github.com/ryanrolds/sqlclosecheck/pkg/analyzer"

func init() { register(sqlclosecheckLinter()) }

// golangci-lint runs the defer-only variant of the analyzer.
func sqlclosecheckLinter() *Linter {
	l := &Linter{Name: "sqlclosecheck"}
	l.Checks = []*Check{{Name: "unclosed-sql-resource", Analyzer: analyzer.NewDeferOnlyAnalyzer(), Default: true}}
	return l
}
