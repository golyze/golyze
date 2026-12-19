package linters

import "github.com/moricho/tparallel"

func init() { register(tparallelLinter()) }

func tparallelLinter() *Linter {
	return &Linter{Name: "tparallel", Checks: []*Check{
		{Name: "parallel-usage", Analyzer: tparallel.Analyzer, Default: true},
	}}
}
