package linters

import (
	"fmt"
	"strconv"

	"github.com/bkielbasa/cyclop/pkg/analyzer"
)

func init() { register(cyclopLinter()) }

func cyclopLinter() *Linter {
	a := analyzer.NewAnalyzer()
	maxComplexity, packageAverage := 10, 0.0
	l := &Linter{Name: "cyclop"}
	l.Checks = []*Check{{Name: "high-complexity", Analyzer: a, Default: true, Doc: "Report functions and packages whose cyclomatic complexity is above the limit."}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			if err := setOptions("cyclop/"+name, o, map[string]any{"max-complexity": &maxComplexity, "package-average": &packageAverage}); err != nil {
				return err
			}
		}
		// golangci-lint leaves a zero setting to the analyzer's own default.
		set := func(flag, v string) error {
			if err := a.Flags.Set(flag, v); err != nil {
				return fmt.Errorf("cyclop: %v", err)
			}
			return nil
		}
		if maxComplexity != 0 {
			if err := set("maxComplexity", strconv.Itoa(maxComplexity)); err != nil {
				return err
			}
		}
		if packageAverage != 0 {
			return set("packageAverage", strconv.FormatFloat(packageAverage, 'g', -1, 64))
		}
		return nil
	}
	return l
}
