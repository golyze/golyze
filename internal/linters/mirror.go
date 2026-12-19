package linters

import (
	"github.com/butuzov/mirror"
)

func init() { register(mirrorLinter()) }

func mirrorLinter() *Linter {
	a := mirror.NewAnalyzer()
	// Test files are linted; golangci-lint leaves their exclusion to its
	// own settings.
	g6SetFlags(a, map[string]any{"with-tests": true})
	l := &Linter{Name: "mirror"}
	l.Checks = []*Check{{Name: "mirror-method", Analyzer: a, Default: true}}
	return l
}
