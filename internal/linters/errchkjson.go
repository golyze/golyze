package linters

import "github.com/breml/errchkjson"

func init() { register(errchkjsonLinter()) }

func errchkjsonLinter() *Linter {
	a := errchkjson.NewAnalyzer()
	errorFree, noExported := false, false
	setFlags := func() error {
		if err := a.Flags.Set("omit-safe", flagValue(!errorFree)); err != nil {
			return err
		}
		return a.Flags.Set("report-no-exported", flagValue(noExported))
	}
	if err := setFlags(); err != nil {
		panic(err)
	}
	l := &Linter{Name: "errchkjson"}
	l.Checks = []*Check{{Name: "unchecked-json-error", Analyzer: a, Default: true}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{option("check-error-free-encoding", &errorFree), option("report-no-exported", &noExported)}
	})
	l.Apply = setFlags
	return l
}
