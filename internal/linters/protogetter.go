package linters

import (
	"github.com/ghostiam/protogetter"
	"golang.org/x/tools/go/analysis"
)

func init() { register(protogetterLinter()) }

func protogetterLinter() *Linter {
	cfg := &protogetter.Config{}
	a := &analysis.Analyzer{
		Name: "protogetter",
		Doc:  "Reports direct reads from proto message fields when getters should be used",
		Run: func(pass *analysis.Pass) (any, error) {
			return nil, protogetter.Run(pass, cfg)
		},
	}
	l := &Linter{Name: "protogetter", Checks: []*Check{{Name: "use-getter", Analyzer: a, Default: true}}}
	l.Configure = checkOptions("protogetter", map[string]map[string]any{
		"use-getter": {
			"skip-generated-by":           &cfg.SkipGeneratedBy,
			"skip-files":                  &cfg.SkipFiles,
			"skip-any-generated":          &cfg.SkipAnyGenerated,
			"replace-first-arg-in-append": &cfg.ReplaceFirstArgInAppend,
		},
	})
	return l
}
