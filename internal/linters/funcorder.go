package linters

import (
	"github.com/manuelarte/funcorder/analyzer"
	"golang.org/x/tools/go/analysis"
)

func init() { register(funcorderLinter()) }

// Each upstream feature is its own check. `alphabetical` only refines the
// constructor and struct-method features upstream, so it is an option of
// those two checks.
func funcorderLinter() *Linter {
	type feature struct {
		name, doc string
		def       bool
		flag      string
	}
	features := []feature{
		{"constructor", "Report constructors placed before their struct or after its methods.", true, analyzer.ConstructorCheckName},
		{"struct-method", "Report unexported methods placed before exported ones.", true, analyzer.StructMethodCheckName},
		{"function", "Report unexported functions placed before exported ones.", false, analyzer.FunctionCheckName},
	}
	alphabetical := map[string]*bool{}
	delegates := map[string]*delegate{}
	l := &Linter{Name: "funcorder"}
	for _, f := range features {
		on := new(bool)
		alphabetical[f.name] = on
		d := newDelegate("funcorder/"+f.name, nil, func() (*analysis.Analyzer, error) {
			a := analyzer.NewAnalyzer()
			for _, flag := range []string{analyzer.ConstructorCheckName, analyzer.StructMethodCheckName, analyzer.FunctionCheckName} {
				v := "false"
				if flag == f.flag {
					v = "true"
				}
				mustSetFlag(a, flag, v)
			}
			if *on {
				mustSetFlag(a, analyzer.AlphabeticalCheckName, "true")
			}
			return a, nil
		})
		l.Checks = append(l.Checks, &Check{Name: f.name, Analyzer: d.Analyzer, Default: f.def, Doc: f.doc})
		delegates[f.name] = d
	}
	l.Message = func(_ *Check, msg string) string { return msg }
	l.Declare = func() map[string][]Option {
		return map[string][]Option{
			"constructor":   {option("alphabetical", alphabetical["constructor"])},
			"struct-method": {option("alphabetical", alphabetical["struct-method"])},
		}
	}
	l.Apply = func() error {
		for _, d := range delegates {
			if err := d.rebuild(); err != nil {
				return err
			}
		}
		return nil
	}
	return l
}
