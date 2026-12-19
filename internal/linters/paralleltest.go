package linters

import (
	"go/version"

	"github.com/kunwardeep/paralleltest/pkg/paralleltest"
	"golang.org/x/tools/go/analysis"
)

func init() { register(paralleltestLinter()) }

func paralleltestLinter() *Linter {
	var ignoreMissing, ignoreMissingSubtests, checkCleanup bool
	// The upstream analyzer keeps its options in the instance and reads them
	// while it runs, so each package gets an instance of its own: the
	// loop-variable option follows the Go version of the package's module.
	a := &analysis.Analyzer{
		Name: "paralleltest",
		Doc:  "Detects missing usage of t.Parallel() method in your Go test",
		Run: func(pass *analysis.Pass) (any, error) {
			inst := paralleltest.NewAnalyzer()
			for flag, v := range map[string]bool{
				"i":                     ignoreMissing,
				"ignoremissingsubtests": ignoreMissingSubtests,
				"checkcleanup":          checkCleanup,
				"ignoreloopVar":         pass.Module != nil && pass.Module.GoVersion != "" && version.Compare("go"+pass.Module.GoVersion, "go1.22") >= 0,
			} {
				if err := inst.Flags.Set(flag, boolString(v)); err != nil {
					return nil, err
				}
			}
			return inst.Run(pass)
		},
	}
	l := &Linter{Name: "paralleltest", Checks: []*Check{{Name: "missing-parallel", Analyzer: a, Default: true}}}
	l.Configure = checkOptions("paralleltest", map[string]map[string]any{
		"missing-parallel": {
			"ignore-missing":          &ignoreMissing,
			"ignore-missing-subtests": &ignoreMissingSubtests,
			"check-cleanup":           &checkCleanup,
		},
	})
	return l
}
