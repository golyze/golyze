package linters

import (
	"strconv"
	"strings"

	"github.com/lasiar/canonicalheader"
)

func init() { register(canonicalheaderLinter()) }

func canonicalheaderLinter() *Linter {
	a := canonicalheader.New()
	exclusions := []string{}
	useDefault := true
	l := &Linter{Name: "canonicalheader", Checks: []*Check{{Name: "non-canonical-header", Analyzer: a, Default: true}}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{option("exclusions", &exclusions), option("use-default-exclusions", &useDefault)}
	})
	l.Apply = func() error {
		if err := a.Flags.Set("exclusions", strings.Join(exclusions, ",")); err != nil {
			return err
		}
		return a.Flags.Set("useDefaultExclusion", strconv.FormatBool(useDefault))
	}
	return l
}
