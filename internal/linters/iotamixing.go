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
	l.Declare = sameOptions(l, func() []Option {
		return []Option{FlagOption("report-individual", &a.Flags, flags.ReportIndividualFlagName)}
	})
	return l
}
