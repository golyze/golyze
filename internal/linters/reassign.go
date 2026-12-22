package linters

import (
	"fmt"
	"strings"

	"github.com/curioswitch/go-reassign"
)

func init() { register(reassignLinter()) }

func reassignLinter() *Linter {
	a := reassign.NewAnalyzer()
	l := &Linter{Name: "reassign"}
	l.Checks = []*Check{{Name: "reassigned-package-variable", Analyzer: a, Default: true}}
	patterns := []string{"Err.*", "EOF"}
	l.Declare = sameOptions(l, func() []Option { return []Option{option("patterns", &patterns)} })
	l.Apply = func() error {
		// An empty list keeps the default.
		list := patterns
		if len(list) == 0 {
			list = []string{"Err.*", "EOF"}
		}
		return a.Flags.Set(reassign.FlagPattern, fmt.Sprintf("^(%s)$", strings.Join(list, "|")))
	}
	return l
}
