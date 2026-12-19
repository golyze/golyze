package linters

import "github.com/stbenjam/no-sprintf-host-port/pkg/analyzer"

func init() { register(nosprintfhostportLinter()) }

func nosprintfhostportLinter() *Linter {
	l := &Linter{Name: "nosprintfhostport"}
	l.Checks = []*Check{{Name: "sprintf-host-port", Analyzer: analyzer.Analyzer, Default: true}}
	return l
}
