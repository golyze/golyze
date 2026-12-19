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
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			var detectOpposite, onlyTwo bool
			var checked []string
			if err := setOptions("nilnil/"+name, o, map[string]any{
				"detect-opposite": &detectOpposite, "only-two": &onlyTwo, "checked-types": &checked,
			}); err != nil {
				return err
			}
			for k, v := range map[string]string{
				"detect-opposite": flagValue(detectOpposite),
				"only-two":        flagValue(onlyTwo),
				"checked-types":   strings.Join(checked, ","),
			} {
				if _, ok := o[k]; !ok || (k == "checked-types" && len(checked) == 0) {
					continue
				}
				if err := a.Flags.Set(k, v); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return l
}
