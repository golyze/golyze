package linters

import (
	im "github.com/AdminBenni/iota-mixing/pkg/analyzer"
	"github.com/AdminBenni/iota-mixing/pkg/analyzer/flags"
)

func init() { register(iotamixingLinter()) }

func iotamixingLinter() *Linter {
	a := im.GetIotaMixingAnalyzer()
	flags.SetupFlags(&a.Flags)
	l := &Linter{Name: "iotamixing"}
	l.Checks = []*Check{{Name: "iota-mixing", Analyzer: a, Default: true, Doc: "Report const blocks that mix iota with explicit values."}}
	l.Configure = func(opts map[string]map[string]any) error {
		return configureChecks(l, opts, func(c *Check, o map[string]any) error {
			return setAnalyzerFlags(c.ID(), a, o, map[string]string{"report-individual": flags.ReportIndividualFlagName})
		})
	}
	return l
}
