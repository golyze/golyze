package linters

import "github.com/maratori/testableexamples/pkg/testableexamples"

func init() { register(testableexamplesLinter()) }

func testableexamplesLinter() *Linter {
	return &Linter{Name: "testableexamples", Checks: []*Check{
		{Name: "missing-example-output", Analyzer: testableexamples.NewAnalyzer(), Default: true},
	}}
}
