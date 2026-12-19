package linters

import "github.com/ykadowak/zerologlint"

func init() { register(zerologlintLinter()) }

func zerologlintLinter() *Linter {
	return &Linter{Name: "zerologlint", Checks: []*Check{
		{Name: "undispatched-event", Analyzer: zerologlint.Analyzer, Default: true},
	}}
}
