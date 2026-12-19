package linters

import grouper "github.com/leonklingele/grouper/pkg/analyzer"

func init() { register(grouperLinter()) }

func grouperLinter() *Linter {
	a := grouper.New()
	l := &Linter{Name: "grouper"}
	l.Checks = []*Check{{Name: "declaration-grouping", Analyzer: a, Default: true, Doc: "Report const, import, type and var declarations that are not grouped as configured."}}
	l.Configure = func(opts map[string]map[string]any) error {
		return configureChecks(l, opts, func(c *Check, o map[string]any) error {
			return setAnalyzerFlags(c.ID(), a, o, map[string]string{
				"const-require-single-const":   grouper.FlagNameConstRequireSingleConst,
				"const-require-grouping":       grouper.FlagNameConstRequireGrouping,
				"import-require-single-import": grouper.FlagNameImportRequireSingleImport,
				"import-require-grouping":      grouper.FlagNameImportRequireGrouping,
				"type-require-single-type":     grouper.FlagNameTypeRequireSingleType,
				"type-require-grouping":        grouper.FlagNameTypeRequireGrouping,
				"var-require-single-var":       grouper.FlagNameVarRequireSingleVar,
				"var-require-grouping":         grouper.FlagNameVarRequireGrouping,
			})
		})
	}
	return l
}
