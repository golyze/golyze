package linters

import (
	"github.com/ClickHouse/clickhouse-go-linter/passes/chbatchclose"
	"github.com/ClickHouse/clickhouse-go-linter/passes/chrowserr"
	"golang.org/x/tools/go/analysis"
)

func init() { register(clickhouselintLinter()) }

func clickhouselintLinter() *Linter {
	l := &Linter{Name: "clickhouselint"}
	for _, a := range []*analysis.Analyzer{chrowserr.NewAnalyzer(), chbatchclose.NewAnalyzer()} {
		l.Checks = append(l.Checks, &Check{Name: a.Name, Analyzer: a, Default: true})
	}
	return l
}
