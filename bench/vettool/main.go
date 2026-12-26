// Command vettool has golyze's analyzers of golang.org/x/tools in the form that
// go vet runs: go vet -vettool=<it>. The analyzers are the same, but go vet
// loads the packages, type-checks them and hands over the facts, so a finding
// that only one of the two has comes from there.
package main

import (
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/unitchecker"

	"github.com/golyze/golyze/internal/linters"
)

func main() {
	var all []*analysis.Analyzer
	for _, name := range []string{"govet", "modernize"} {
		for _, c := range linters.Get(name).Checks {
			all = append(all, c.Analyzer)
		}
	}
	unitchecker.Main(all...)
}
