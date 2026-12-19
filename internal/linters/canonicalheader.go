package linters

import (
	"strings"

	"github.com/lasiar/canonicalheader"
)

func init() { register(canonicalheaderLinter()) }

func canonicalheaderLinter() *Linter {
	a := canonicalheader.New()
	exclusions := []string{}
	useDefault := true
	l := &Linter{Name: "canonicalheader", Checks: []*Check{{Name: "non-canonical-header", Analyzer: a, Default: true}}}
	l.Configure = func(opts map[string]map[string]any) error {
		err := checkOptions("canonicalheader", map[string]map[string]any{
			"non-canonical-header": {"exclusions": &exclusions, "use-default-exclusions": &useDefault},
		})(opts)
		if err != nil {
			return err
		}
		if len(exclusions) > 0 {
			if err := a.Flags.Set("exclusions", strings.Join(exclusions, ",")); err != nil {
				return err
			}
		}
		return a.Flags.Set("useDefaultExclusion", boolString(useDefault))
	}
	return l
}

func boolString(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
