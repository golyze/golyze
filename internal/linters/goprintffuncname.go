package linters

import "github.com/golangci/go-printf-func-name/pkg/analyzer"

func init() { register(goprintffuncnameLinter()) }

func goprintffuncnameLinter() *Linter {
	l := &Linter{Name: "goprintffuncname"}
	l.Checks = []*Check{{Name: "printf-func-name", Analyzer: analyzer.Analyzer, Default: true}}
	return l
}
