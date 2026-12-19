package linters

import "4d63.com/gochecknoglobals/checknoglobals"

func init() { register(gochecknoglobalsLinter()) }

func gochecknoglobalsLinter() *Linter {
	l := &Linter{Name: "gochecknoglobals"}
	l.Checks = []*Check{{Name: "global-variable", Analyzer: checknoglobals.Analyzer(), Default: true, Doc: "Report global variables."}}
	return l
}
