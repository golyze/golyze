package linters

import "github.com/Abirdcfly/dupword"

func init() { register(dupwordLinter()) }

func dupwordLinter() *Linter {
	l := &Linter{Name: "dupword"}
	l.Checks = []*Check{{Name: "duplicate-word", Analyzer: dupword.NewAnalyzer(), Default: true, Doc: "Report duplicate words in the source code."}}
	l.Configure = func(opts map[string]map[string]any) error {
		// golangci-lint names the option keywords; the analyzer's flag is keyword.
		for _, o := range opts {
			if v, ok := o["keywords"]; ok {
				delete(o, "keywords")
				o["keyword"] = v
			}
		}
		return textFlagOptions(l, opts)
	}
	return l
}
