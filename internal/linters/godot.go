package linters

import (
	"cmp"

	"github.com/tetafro/godot"
	"golang.org/x/tools/go/analysis"
)

func init() { register(godotLinter()) }

var godotSettings = godot.Settings{Scope: godot.DeclScope, Period: true}

var godotAnalyzer = &analysis.Analyzer{
	Name: "godot",
	Doc:  "Check if comments end in a period",
	Run: func(pass *analysis.Pass) (any, error) {
		pass = onDisk(pass)
		s := godotSettings
		s.Scope = cmp.Or(s.Scope, godot.DeclScope)
		for _, file := range pass.Files {
			issues, err := godot.Run(file, pass.Fset, s)
			if err != nil {
				return nil, err
			}
			f := pass.Fset.File(file.Pos())
			for _, i := range issues {
				pass.Report(analysis.Diagnostic{
					Pos:     f.Pos(i.Pos.Offset),
					End:     endOfLine(f, i.Pos.Line),
					Message: i.Message,
				})
			}
		}
		return nil, nil
	},
}

func godotLinter() *Linter {
	l := &Linter{Name: "godot"}
	l.Checks = []*Check{{Name: "comment-period", Analyzer: godotAnalyzer, Default: true, Doc: "Check if comments end in a period."}}
	l.Declare = sameOptions(l, func() []Option {
		s := &godotSettings
		return []Option{
			option("scope", (*string)(&s.Scope)), option("exclude", &s.Exclude),
			option("capital", &s.Capital), option("period", &s.Period),
		}
	})
	return l
}
