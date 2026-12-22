package linters

import (
	"cmp"
	"strconv"

	"github.com/bkielbasa/cyclop/pkg/analyzer"
)

func init() { register(cyclopLinter()) }

func cyclopLinter() *Linter {
	a := analyzer.NewAnalyzer()
	const defaultMax = 10
	maxComplexity, packageAverage := defaultMax, 0.0
	l := &Linter{Name: "cyclop"}
	l.Checks = []*Check{{Name: "high-complexity", Analyzer: a, Default: true, Doc: "Report functions and packages whose cyclomatic complexity is above the limit."}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{option("max-complexity", &maxComplexity), option("package-average", &packageAverage)}
	})
	l.Apply = func() error {
		// golangci-lint leaves a zero setting to the analyzer's own default.
		if err := a.Flags.Set("maxComplexity", strconv.Itoa(cmp.Or(maxComplexity, defaultMax))); err != nil {
			return err
		}
		return a.Flags.Set("packageAverage", strconv.FormatFloat(packageAverage, 'g', -1, 64))
	}
	return l
}
