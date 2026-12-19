package linters

import "4d63.com/gocheckcompilerdirectives/checkcompilerdirectives"

func init() { register(gocheckcompilerdirectivesLinter()) }

func gocheckcompilerdirectivesLinter() *Linter {
	l := &Linter{Name: "gocheckcompilerdirectives"}
	l.Checks = []*Check{{Name: "invalid-compiler-directive", Analyzer: checkcompilerdirectives.Analyzer(), Default: true, Doc: "Report misspelled or malformed Go compiler directives."}}
	return l
}
