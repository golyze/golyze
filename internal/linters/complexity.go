package linters

import (
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
	"sort"
	"strings"

	"github.com/fzipp/gocyclo"
	"github.com/uudashr/gocognit"
	"golang.org/x/tools/go/analysis"
)

func init() {
	register(gocycloLinter())
	register(gocognitLinter())
}

// cxFormatCode quotes a code fragment the way golangci-lint's messages do.
func cxFormatCode(code string) string {
	if strings.Contains(code, "`") {
		return code
	}
	return fmt.Sprintf("%#q", code)
}

// cxGoFilePosition is the position of a file's start under //line
// adjustment, unless the adjustment leaves Go source; ok is false for
// files that are not Go source (cgo output).
func cxGoFilePosition(pass *analysis.Pass, f *ast.File) (token.Position, bool) {
	pos := pass.Fset.PositionFor(f.Pos(), true)
	if filepath.Ext(pos.Filename) != ".go" {
		pos = pass.Fset.PositionFor(f.Pos(), false)
	}
	return pos, filepath.Ext(pos.Filename) == ".go"
}

func gocycloLinter() *Linter {
	minComplexity := 30
	a := &analysis.Analyzer{
		Name: "gocyclo",
		Doc:  "Computes and checks the cyclomatic complexity of functions",
		Run: func(pass *analysis.Pass) (any, error) {
			var stats gocyclo.Stats
			for _, f := range pass.Files {
				stats = gocyclo.AnalyzeASTFile(f, pass.Fset, stats)
			}
			if len(stats) == 0 {
				return nil, nil
			}
			for _, s := range stats.SortAndFilter(-1, minComplexity) {
				pass.Report(analysis.Diagnostic{
					Pos: position(pass, s.Pos.Filename, s.Pos.Offset),
					Message: fmt.Sprintf("cyclomatic complexity %d of func %s is high (> %d)",
						s.Complexity, cxFormatCode(s.FuncName), minComplexity),
				})
			}
			return nil, nil
		},
	}
	l := &Linter{Name: "gocyclo", Reporter: true}
	l.Checks = []*Check{{Name: "high-complexity", Analyzer: a, Default: true, Doc: "Report functions whose cyclomatic complexity is above the limit."}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			if err := setOptions("gocyclo/"+name, o, map[string]any{"min-complexity": &minComplexity}); err != nil {
				return err
			}
		}
		return nil
	}
	return l
}

func gocognitLinter() *Linter {
	minComplexity := 30
	a := &analysis.Analyzer{
		Name: "gocognit",
		Doc:  "Computes and checks the cognitive complexity of functions",
		Run: func(pass *analysis.Pass) (any, error) {
			var stats []gocognit.Stat
			for _, f := range pass.Files {
				stats = gocognit.ComplexityStats(f, pass.Fset, stats)
			}
			sort.SliceStable(stats, func(i, j int) bool { return stats[i].Complexity > stats[j].Complexity })
			for _, s := range stats {
				if s.Complexity <= minComplexity {
					break
				}
				pass.Report(analysis.Diagnostic{
					Pos: position(pass, s.Pos.Filename, s.Pos.Offset),
					Message: fmt.Sprintf("cognitive complexity %d of func %s is high (> %d)",
						s.Complexity, cxFormatCode(s.FuncName), minComplexity),
				})
			}
			return nil, nil
		},
	}
	l := &Linter{Name: "gocognit", Reporter: true}
	l.Checks = []*Check{{Name: "high-complexity", Analyzer: a, Default: true, Doc: "Report functions whose cognitive complexity is above the limit."}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			if err := setOptions("gocognit/"+name, o, map[string]any{"min-complexity": &minComplexity}); err != nil {
				return err
			}
		}
		return nil
	}
	return l
}
