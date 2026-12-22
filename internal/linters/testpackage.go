package linters

import (
	"strings"

	"github.com/maratori/testpackage/pkg/testpackage"
)

func init() { register(testpackageLinter()) }

func testpackageLinter() *Linter {
	a := testpackage.NewAnalyzer()
	allowPackages := []string{"main"}
	skipRegexp := testpackage.SkipRegexpFlagDefault
	l := &Linter{Name: "testpackage", Checks: []*Check{{Name: "external-test-package", Analyzer: a, Default: true}}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{option("skip-regexp", &skipRegexp), option("allow-packages", &allowPackages)}
	})
	l.Apply = func() error {
		if err := a.Flags.Set(testpackage.SkipRegexpFlagName, skipRegexp); err != nil {
			return err
		}
		return a.Flags.Set(testpackage.AllowPackagesFlagName, strings.Join(allowPackages, ","))
	}
	return l
}
