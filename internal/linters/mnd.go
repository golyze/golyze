package linters

import (
	"go/ast"
	"regexp"
	"strings"

	"github.com/tommy-muehle/go-mnd/v2/checks"
	"github.com/tommy-muehle/go-mnd/v2/config"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
)

func init() { register(mndLinter()) }

type mndSettings struct {
	ignoredNumbers, ignoredFiles, ignoredFunctions []string
}

type mndChecker interface {
	NodeFilter() []ast.Node
	Check(n ast.Node)
}

// mndPatterns compiles the patterns as go-mnd does, which panics on a broken
// one: it splits them at commas first.
func mndPatterns(v any) error {
	list, err := stringList(v)
	if err != nil {
		return err
	}
	for p := range strings.SplitSeq(strings.Join(list, ","), ",") {
		if _, err := regexp.Compile(p); err != nil {
			return err
		}
	}
	return nil
}

// mndLinter runs go-mnd's checkers one analyzer each, so a check can be
// enabled alone; upstream runs them together and tells them apart only
// by the `checks` setting, which the rule IDs replace.
func mndLinter() *Linter {
	var o mndSettings
	l := &Linter{Name: "mnd"}
	for _, c := range []struct {
		name string
		make func(*analysis.Pass, *config.Config) mndChecker
	}{
		{checks.ArgumentCheck, func(p *analysis.Pass, c *config.Config) mndChecker { return checks.NewArgumentAnalyzer(p, c) }},
		{checks.CaseCheck, func(p *analysis.Pass, c *config.Config) mndChecker { return checks.NewCaseAnalyzer(p, c) }},
		{checks.ConditionCheck, func(p *analysis.Pass, c *config.Config) mndChecker { return checks.NewConditionAnalyzer(p, c) }},
		{checks.OperationCheck, func(p *analysis.Pass, c *config.Config) mndChecker { return checks.NewOperationAnalyzer(p, c) }},
		{checks.ReturnCheck, func(p *analysis.Pass, c *config.Config) mndChecker { return checks.NewReturnAnalyzer(p, c) }},
		{checks.AssignCheck, func(p *analysis.Pass, c *config.Config) mndChecker { return checks.NewAssignAnalyzer(p, c) }},
	} {
		a := &analysis.Analyzer{
			Name:             "mnd-" + c.name,
			Doc:              "magic number detector: " + c.name,
			Requires:         []*analysis.Analyzer{inspect.Analyzer},
			RunDespiteErrors: true,
			Run: func(pass *analysis.Pass) (any, error) {
				conf := config.WithOptions(
					config.WithCustomChecks(c.name),
					config.WithIgnoredFiles(strings.Join(o.ignoredFiles, ",")),
					config.WithIgnoredFunctions(strings.Join(o.ignoredFunctions, ",")),
					config.WithIgnoredNumbers(strings.Join(o.ignoredNumbers, ",")),
				)
				checker := c.make(pass, conf)
				pass.ResultOf[inspect.Analyzer].(*inspector.Inspector).Preorder(checker.NodeFilter(), func(n ast.Node) {
					for _, re := range conf.IgnoredFiles {
						if re.String() != "" && re.MatchString(pass.Fset.PositionFor(n.Pos(), true).Filename) {
							return
						}
					}
					checker.Check(n)
				})
				return nil, nil
			},
		}
		l.Checks = append(l.Checks, &Check{Name: c.name, Analyzer: a, Default: true})
	}
	// golangci-lint reports the analyzer under the linter's name.
	l.Message = func(_ *Check, msg string) string { return msg }
	l.Declare = sameOptions(l, func() []Option {
		return []Option{
			option("ignored-numbers", &o.ignoredNumbers),
			checkedOption(option("ignored-files", &o.ignoredFiles), mndPatterns),
			checkedOption(option("ignored-functions", &o.ignoredFunctions), mndPatterns),
		}
	})
	return l
}
