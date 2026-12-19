package linters

import (
	"github.com/gostaticanalysis/forcetypeassert"
)

func init() { register(forcetypeassertLinter()) }

func forcetypeassertLinter() *Linter {
	l := &Linter{Name: "forcetypeassert"}
	l.Checks = []*Check{{Name: "forced-type-assertion", Analyzer: forcetypeassert.Analyzer, Default: true}}
	return l
}
