package linters

import "github.com/Antonboom/errname/pkg/analyzer"

func init() { register(errnameLinter()) }

func errnameLinter() *Linter {
	l := &Linter{Name: "errname"}
	l.Checks = []*Check{{Name: "error-naming", Analyzer: analyzer.New(), Default: true}}
	return l
}
