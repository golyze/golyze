package linters

import "go.augendre.info/arangolint/pkg/analyzer"

func init() { register(arangolintLinter()) }

func arangolintLinter() *Linter {
	l := &Linter{Name: "arangolint"}
	l.Checks = []*Check{{Name: "arangodb-usage", Analyzer: analyzer.NewAnalyzer(), Default: true}}
	return l
}
