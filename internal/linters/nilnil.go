package linters

import (
	"strings"

	"github.com/Antonboom/nilnil/pkg/analyzer"
)

func init() { register(nilnilLinter()) }

func nilnilLinter() *Linter {
	a := analyzer.New()
	l := &Linter{Name: "nilnil"}
	l.Checks = []*Check{{Name: "nil-nil-return", Analyzer: a, Default: true}}
	l.Declare = sameOptions(l, func() []Option {
		checked := listFlagOption("checked-types", &a.Flags, "checked-types")
		set := checked.Set
		checked.accepts = nil
		checked.Set = func(v any) error {
			list, err := stringList(v)
			if err != nil || len(list) == 0 {
				return err
			}
			return set(strings.Join(list, ","))
		}
		return append(boolFlagOptions(&a.Flags, map[string]string{
			"detect-opposite": "detect-opposite", "only-two": "only-two",
		}), checked)
	})
	return l
}
