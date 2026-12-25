package linters

import (
	"go/token"
	"strings"

	"github.com/matoous/godox"
	"golang.org/x/tools/go/analysis"
)

func init() { register(godoxLinter()) }

// godox uses these keywords too when the list is empty.
var godoxKeywords = []string{"TODO", "BUG", "FIXME"}

var godoxAnalyzer = &analysis.Analyzer{
	Name: "godox",
	Doc:  "Detects usage of FIXME, TODO and other keywords inside comments",
	Run: func(pass *analysis.Pass) (any, error) {
		for _, file := range pass.Files {
			if _, ok := goSourceFile(pass, file); !ok {
				continue
			}
			messages, err := godox.Run(file, pass.Fset, godoxKeywords...)
			if err != nil {
				return nil, err
			}
			ft := pass.Fset.File(file.Pos())
			for _, m := range messages {
				msg := strings.TrimRight(m.Message, "\n")
				// godox prefixes its message with the position; only the part
				// from "Line contains" is the report.
				msg = msg[strings.Index(msg, "Line contains"):]
				// The line and column of m.Pos follow //line directives, so they
				// may name no line of the file; its offset does not.
				at := ft.PositionFor(ft.Pos(m.Pos.Offset), false)
				pass.Report(analysis.Diagnostic{Pos: ft.LineStart(at.Line) + token.Pos(at.Column), Message: msg})
			}
		}
		return nil, nil
	},
}

func godoxLinter() *Linter {
	l := &Linter{Name: "godox"}
	l.Checks = []*Check{{Name: "todo-comment", Analyzer: godoxAnalyzer, Default: true, Doc: "Report TODO, BUG and FIXME style keywords in comments."}}
	l.Declare = sameOptions(l, func() []Option { return []Option{option("keywords", &godoxKeywords)} })
	return l
}
