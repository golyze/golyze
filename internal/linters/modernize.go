package linters

import (
	"golang.org/x/tools/go/analysis/passes/modernize"
)

func init() { register(modernizeLinter()) }

// modernize is x/tools' suite; golangci-lint's `disable` setting is the
// check selection golyze already has, so the linter takes no options.
func modernizeLinter() *Linter {
	l := &Linter{Name: "modernize"}
	for _, a := range modernize.Suite {
		l.Checks = append(l.Checks, &Check{Name: a.Name, Analyzer: a, Default: true, IgnoresGoMod: true})
	}
	return l
}
