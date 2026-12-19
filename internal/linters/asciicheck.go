package linters

import "github.com/golangci/asciicheck"

func init() { register(asciicheckLinter()) }

func asciicheckLinter() *Linter {
	l := &Linter{Name: "asciicheck"}
	l.Checks = []*Check{{Name: "non-ascii-identifier", Analyzer: asciicheck.NewAnalyzer(), Default: true, Doc: "Report identifiers with non-ASCII symbols."}}
	return l
}
