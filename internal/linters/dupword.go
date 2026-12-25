package linters

import (
	"go/ast"
	"go/token"
	"maps"
	"slices"
	"strconv"

	"github.com/Abirdcfly/dupword"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
)

func init() { register(dupwordLinter()) }

func dupwordLinter() *Linter {
	a := dupword.NewAnalyzer()
	run := a.Run
	a.Run = func(pass *analysis.Pass) (any, error) { return run(withoutBrokenStrings(pass)) }
	l := &Linter{Name: "dupword"}
	l.Checks = []*Check{{Name: "duplicate-word", Analyzer: a, Default: true, Doc: "Report duplicate words in the source code."}}
	l.Declare = sameOptions(l, func() []Option {
		// golangci-lint names the option keywords; the analyzer's flag is
		// keyword. The flag adds to what it holds, and keywords, set after
		// keyword, replaces it.
		keywords := listFlagOption("keywords", &a.Flags, "keyword")
		set := keywords.Set
		keywords.Set = func(v any) error {
			keywords.Reset()
			return set(v)
		}
		return []Option{
			FlagOption("comments-only", &a.Flags, "comments-only"),
			listFlagOption("ignore", &a.Flags, "ignore"),
			listFlagOption("keyword", &a.Flags, "keyword"),
			keywords,
			FlagOption("skip-raw-strings", &a.Flags, "skip-raw-strings"),
		}
	})
	return l
}

// withoutBrokenStrings returns the pass with syntax trees in which a string
// that a syntax error left incomplete is no string. dupword prints a line to
// stdout for each of them, in the middle of golyze's output.
func withoutBrokenStrings(pass *analysis.Pass) *analysis.Pass {
	broken := map[*ast.BasicLit]*ast.BasicLit{}
	for n := range pass.ResultOf[inspect.Analyzer].(*inspector.Inspector).PreorderSeq((*ast.BasicLit)(nil)) {
		lit := n.(*ast.BasicLit)
		if lit.Kind != token.STRING {
			continue
		}
		if _, err := strconv.Unquote(lit.Value); err != nil {
			c := *lit
			c.Kind = token.ILLEGAL
			broken[lit] = &c
		}
	}
	if len(broken) == 0 {
		return pass
	}
	p := *pass
	p.Files = slices.Clone(pass.Files)
	for i, f := range p.Files {
		p.Files[i] = copyWith(f, broken, map[ast.Node]ast.Node{})
	}
	p.ResultOf = maps.Clone(pass.ResultOf)
	p.ResultOf[inspect.Analyzer] = inspector.New(p.Files)
	return &p
}
