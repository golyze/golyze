package linters

import "github.com/sivchari/containedctx"

func init() { register(containedctxLinter()) }

func containedctxLinter() *Linter {
	return &Linter{Name: "containedctx", Checks: []*Check{
		{Name: "contained-context", Analyzer: containedctx.Analyzer, Default: true},
	}}
}
