package linters

import (
	"github.com/ldez/exptostd"
)

func init() { register(exptostdLinter()) }

func exptostdLinter() *Linter {
	l := &Linter{Name: "exptostd"}
	l.Checks = []*Check{{Name: "exp-to-std", Analyzer: exptostd.NewAnalyzer(), Default: true, IgnoresGoMod: true}}
	return l
}
