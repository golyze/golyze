package linters

import (
	"fmt"
	"strconv"

	"github.com/yagipy/maintidx"
)

func init() { register(maintidxLinter()) }

func maintidxLinter() *Linter {
	under := 20
	l := &Linter{Name: "maintidx"}
	l.Checks = []*Check{{Name: "low-maintainability", Analyzer: maintidx.Analyzer, Default: true, Doc: "Report functions whose maintainability index is below the limit."}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			if err := setOptions("maintidx/"+name, o, map[string]any{"under": &under}); err != nil {
				return err
			}
		}
		if err := maintidx.Analyzer.Flags.Set("under", strconv.Itoa(under)); err != nil {
			return fmt.Errorf("maintidx: %v", err)
		}
		return nil
	}
	return l
}
