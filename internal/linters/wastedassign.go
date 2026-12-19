package linters

import (
	"github.com/sanposhiho/wastedassign/v2"
)

func init() { register(wastedassignLinter()) }

func wastedassignLinter() *Linter {
	l := &Linter{Name: "wastedassign"}
	l.Checks = []*Check{{Name: "wasted-assignment", Analyzer: wastedassign.Analyzer, Default: true}}
	return l
}
