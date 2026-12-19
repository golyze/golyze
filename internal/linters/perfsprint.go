package linters

import (
	"github.com/catenacyber/perfsprint/analyzer"
)

func init() { register(perfsprintLinter()) }

func perfsprintLinter() *Linter {
	a := analyzer.New()
	g6SetFlags(a, map[string]any{
		"fiximports":     false,
		"integer-format": true,
		"int-conversion": true,
		"error-format":   true,
		"err-error":      false,
		"errorf":         true,
		"string-format":  true,
		"sprintf1":       true,
		"strconcat":      true,
		"bool-format":    true,
		"hex-format":     true,
		"concat-loop":    true,
		"loop-other-ops": false,
	})
	keys := map[string]string{}
	for _, k := range []string{
		"integer-format", "int-conversion", "error-format", "err-error", "errorf", "string-format",
		"sprintf1", "strconcat", "bool-format", "hex-format", "concat-loop", "loop-other-ops",
	} {
		keys[k] = k
	}
	l := &Linter{Name: "perfsprint"}
	l.Checks = []*Check{{Name: "faster-alternative", Analyzer: a, Default: true}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			if err := g6FlagOptions("perfsprint/"+name, a, o, keys); err != nil {
				return err
			}
		}
		return nil
	}
	return l
}
