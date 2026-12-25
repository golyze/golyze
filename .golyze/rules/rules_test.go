package rules

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

// The examples of each rule are in testdata/src, in the package with its name. A
// comment with want, and a regular expression for the message, marks each line
// that the rule has to report.
func TestRules(t *testing.T) {
	for _, a := range Analyzers {
		t.Run(a.Name, func(t *testing.T) { analysistest.Run(t, analysistest.TestData(), a, a.Name) })
	}
}
