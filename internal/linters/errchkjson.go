package linters

import "github.com/breml/errchkjson"

func init() { register(errchkjsonLinter()) }

func errchkjsonLinter() *Linter {
	a := errchkjson.NewAnalyzer()
	// golangci-lint's default: check-error-free-encoding is off, so safe
	// calls are omitted.
	if err := a.Flags.Set("omit-safe", "true"); err != nil {
		panic(err)
	}
	l := &Linter{Name: "errchkjson"}
	l.Checks = []*Check{{Name: "unchecked-json-error", Analyzer: a, Default: true}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			var errorFree, noExported bool
			if err := setOptions("errchkjson/"+name, o, map[string]any{
				"check-error-free-encoding": &errorFree, "report-no-exported": &noExported,
			}); err != nil {
				return err
			}
			if _, ok := o["check-error-free-encoding"]; ok {
				if err := a.Flags.Set("omit-safe", flagValue(!errorFree)); err != nil {
					return err
				}
			}
			if _, ok := o["report-no-exported"]; ok {
				if err := a.Flags.Set("report-no-exported", flagValue(noExported)); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return l
}
