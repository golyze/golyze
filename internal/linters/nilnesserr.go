package linters

import (
	"fmt"

	"github.com/alingse/nilnesserr"
)

func init() { register(nilnesserrLinter()) }

func nilnesserrLinter() *Linter {
	a, err := nilnesserr.NewAnalyzer(nilnesserr.LinterSetting{})
	if err != nil {
		panic(fmt.Sprintf("nilnesserr: %v", err))
	}
	l := &Linter{Name: "nilnesserr"}
	l.Checks = []*Check{{Name: "nilness-error", Analyzer: a, Default: true}}
	return l
}
