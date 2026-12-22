package linters

import (
	"strconv"

	"github.com/yagipy/maintidx"
)

func init() { register(maintidxLinter()) }

func maintidxLinter() *Linter {
	under := 20
	l := &Linter{Name: "maintidx"}
	l.Checks = []*Check{{Name: "low-maintainability", Analyzer: maintidx.Analyzer, Default: true, Doc: "Report functions whose maintainability index is below the limit."}}
	l.Declare = sameOptions(l, func() []Option { return []Option{option("under", &under)} })
	l.Apply = func() error { return maintidx.Analyzer.Flags.Set("under", strconv.Itoa(under)) }
	return l
}
