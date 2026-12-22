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
			position, ok := goSourceFile(pass, file)
			if !ok {
				continue
			}
			messages, err := godox.Run(file, pass.Fset, godoxKeywords...)
			if err != nil {
				return nil, err
			}
			nonAdj := pass.Fset.PositionFor(file.Pos(), false)
			ft := pass.Fset.File(file.Pos())
			for _, m := range messages {
				msg := strings.TrimRight(m.Message, "\n")
				// godox prefixes its message with the position; only the part
				// from "Line contains" is the report.
				msg = msg[strings.Index(msg, "Line contains"):]
				line := m.Pos.Line + nonAdj.Line - position.Line
				pass.Report(analysis.Diagnostic{Pos: ft.LineStart(line) + token.Pos(m.Pos.Column), Message: msg})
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
