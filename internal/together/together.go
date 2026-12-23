// Package together lets rules say what they do for each other, so that its cost
// is not taken for that of the rule that happens to come first.
package together

import (
	"sync"

	"golang.org/x/tools/go/analysis"
)

// Counter calls run and counts its cost for those of the analyzers that run
// on the package.
type Counter func(name string, analyzers []*analysis.Analyzer, run func())

var counters sync.Map // *analysis.Pass -> Counter

// Run calls run, which the first of the analyzers that runs on a package does
// for all of them. Where costs are counted, it goes by the name. It must be
// called on the goroutine that called the analyzer of pass.
func Run(pass *analysis.Pass, name string, analyzers []*analysis.Analyzer, run func()) {
	if c, ok := counters.Load(pass); ok {
		c.(Counter)(name, analyzers, run)
		return
	}
	run()
}

// Count has c count what pass does together, until stop.
func Count(pass *analysis.Pass, c Counter) (stop func()) {
	counters.Store(pass, c)
	return func() { counters.Delete(pass) }
}
