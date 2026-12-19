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
	l.Configure = func(opts map[string]map[string]any) error {
		err := checkOptions("testpackage", map[string]map[string]any{
			"external-test-package": {"skip-regexp": &skipRegexp, "allow-packages": &allowPackages},
		})(opts)
		if err != nil {
			return err
		}
		if err := a.Flags.Set(testpackage.SkipRegexpFlagName, skipRegexp); err != nil {
			return err
		}
		return a.Flags.Set(testpackage.AllowPackagesFlagName, strings.Join(allowPackages, ","))
	}
	return l
}
