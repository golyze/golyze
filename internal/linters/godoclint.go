package linters

import (
	"fmt"
	"os"

	glanalysis "github.com/godoc-lint/godoc-lint/pkg/analysis"
	glcheck "github.com/godoc-lint/godoc-lint/pkg/check"
	glconfig "github.com/godoc-lint/godoc-lint/pkg/config"
	glinspect "github.com/godoc-lint/godoc-lint/pkg/inspect"
	"github.com/godoc-lint/godoc-lint/pkg/model"
)

func init() { register(godoclintLinter()) }

// Upstream runs all its rules in one analyzer and tells them apart only by
// configuration. Each check here is an analyzer of its own that enables a
// single rule, and all of them share one inspector.
func godoclintLinter() *Linter {
	baseDir, _ := os.Getwd()
	noExit := func(int, error) {}
	// The include-tests options below are what golangci-lint passes: tests
	// are filtered by its own exclusions, not by godoclint.
	newOptions := func() *glconfig.PlainRuleOptions {
		t, f := true, false
		return &glconfig.PlainRuleOptions{
			MaxLenIncludeTests:               &t,
			MaxLenIgnorePatterns:             []string{`^\+kubebuilder:`},
			PkgDocIncludeTests:               &f,
			SinglePkgDocIncludeTests:         &t,
			RequirePkgDocIncludeTests:        &f,
			RequireDocIncludeTests:           &t,
			StartWithNameIncludeTests:        &f,
			RequireStdlibDoclinkIncludeTests: &t,
			NoUnusedLinkIncludeTests:         &t,
		}
	}
	inspectorConfig := glconfig.NewOnceConfigBuilder(glconfig.NewConfigBuilder(baseDir).WithBaseDirPlainConfig(&glconfig.PlainConfig{Options: newOptions()}))
	inspector := glinspect.NewInspector(inspectorConfig, noExit)
	registry := glcheck.NewPopulatedRegistry()

	rules := []struct {
		rule model.Rule
		def  bool
		doc  string
	}{
		{model.PkgDocRule, true, "Package godoc must start with the package name."},
		{model.SinglePkgDocRule, true, "A package must have a single godoc."},
		{model.RequirePkgDocRule, false, "A package must have a godoc."},
		{model.StartWithNameRule, true, "Symbol godoc must start with the symbol name."},
		{model.RequireDocRule, false, "Symbols must have a godoc."},
		{model.DeprecatedRule, true, "Deprecation notes must be formatted correctly."},
		{model.RequireStdlibDoclinkRule, false, "Standard library symbols in godoc must be doc links."},
		{model.MaxLenRule, false, "Godoc lines must not be too long."},
		{model.NoUnusedLinkRule, false, "Godoc link definitions must be used."},
	}
	l := &Linter{Name: "godoclint", Message: func(_ *Check, msg string) string { return msg }}
	options := map[string]*glconfig.PlainRuleOptions{}
	for _, r := range rules {
		pc := &glconfig.PlainConfig{Default: new(string(model.DefaultSetNone)), Enable: []string{string(r.rule)}, Options: newOptions()}
		options[string(r.rule)] = pc.Options
		cb := glconfig.NewOnceConfigBuilder(glconfig.NewConfigBuilder(baseDir).WithBaseDirPlainConfig(pc))
		a := glanalysis.NewAnalyzer(baseDir, cb, registry, inspector, noExit).GetAnalyzer()
		a.Name = "godoclint/" + string(r.rule)
		l.Checks = append(l.Checks, &Check{Name: string(r.rule), Analyzer: a, Default: r.def, Doc: r.doc})
	}
	l.Configure = func(opts map[string]map[string]any) error {
		return configureChecks(l, opts, func(c *Check, o map[string]any) error {
			po := options[c.Name]
			dst := map[string]any{}
			var length int
			var ignoreExported, ignoreUnexported, includeUnexported bool
			switch c.Name {
			case "max-len":
				dst["length"] = &length
			case "require-doc":
				dst["ignore-exported"] = &ignoreExported
				dst["ignore-unexported"] = &ignoreUnexported
			case "start-with-name":
				dst["include-unexported"] = &includeUnexported
			}
			if err := setOptions(c.ID(), o, dst); err != nil {
				return err
			}
			for k := range o {
				switch k {
				case "length":
					if length < 0 {
						return fmt.Errorf("%s: option %q: want a non-negative integer", c.ID(), k)
					}
					po.MaxLenLength = new(uint(length))
				case "ignore-exported":
					po.RequireDocIgnoreExported = &ignoreExported
				case "ignore-unexported":
					po.RequireDocIgnoreUnexported = &ignoreUnexported
				case "include-unexported":
					po.StartWithNameIncludeUnexported = &includeUnexported
				}
			}
			return nil
		})
	}
	return l
}
