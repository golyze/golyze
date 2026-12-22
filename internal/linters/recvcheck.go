package linters

import (
	"github.com/raeperd/recvcheck"
	"golang.org/x/tools/go/analysis"
)

func init() { register(recvcheckLinter()) }

func recvcheckLinter() *Linter {
	var cfg recvcheck.Settings
	d := newDelegate("recvcheck", nil, func() (*analysis.Analyzer, error) {
		return recvcheck.NewAnalyzer(cfg), nil
	})
	l := &Linter{Name: "recvcheck"}
	l.Checks = []*Check{{Name: "mixed-receivers", Analyzer: d.Analyzer, Default: true}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{option("disable-builtin", &cfg.DisableBuiltin), option("exclusions", &cfg.Exclusions)}
	})
	l.Apply = d.rebuild
	return l
}
