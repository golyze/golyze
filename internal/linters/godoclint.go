package linters

import (
	"os"

	glanalysis "github.com/godoc-lint/godoc-lint/pkg/analysis"
	glcheck "github.com/godoc-lint/godoc-lint/pkg/check"
	glconfig "github.com/godoc-lint/godoc-lint/pkg/config"
	glinspect "github.com/godoc-lint/godoc-lint/pkg/inspect"
	"github.com/godoc-lint/godoc-lint/pkg/model"
	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/suppress"
)

func init() { register(godoclintLinter()) }

// Upstream runs all its rules in one analyzer and tells them apart only by
// configuration. Each check here is an analyzer of its own that enables a
// single rule, and all of them share one inspector.
func godoclintLinter() *Linter {
	baseDir, _ := os.Getwd() //golyze:ignore local/linter-input -- where godoclint looks for a .godoclint.yaml, of which the cache sees no change yet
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
	inspector.GetAnalyzer().Run = godoclintInspect(inspector.GetAnalyzer().Run)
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
	// Upstream's defaults.
	length, ignoreUnexported := uint(77), true
	var ignoreExported, includeUnexported bool
	var delegates []*delegate
	for _, r := range rules {
		// An analyzer reads its configuration once, on the first package.
		d := newDelegate("godoclint/"+string(r.rule), nil, func() (*analysis.Analyzer, error) {
			o := newOptions()
			o.MaxLenLength = &length
			o.RequireDocIgnoreExported = &ignoreExported
			o.RequireDocIgnoreUnexported = &ignoreUnexported
			o.StartWithNameIncludeUnexported = &includeUnexported
			pc := &glconfig.PlainConfig{Default: new(string(model.DefaultSetNone)), Enable: []string{string(r.rule)}, Options: o}
			cb := glconfig.NewOnceConfigBuilder(glconfig.NewConfigBuilder(baseDir).WithBaseDirPlainConfig(pc))
			return glanalysis.NewAnalyzer(baseDir, cb, registry, inspector, noExit).GetAnalyzer(), nil
		})
		delegates = append(delegates, d)
		l.Checks = append(l.Checks, &Check{Name: string(r.rule), Analyzer: d.Analyzer, Default: r.def, Doc: r.doc})
	}
	l.Declare = func() map[string][]Option {
		return map[string][]Option{
			string(model.MaxLenRule): {parsedOption("length", IntType, int(length), &length, uintOpt)},
			string(model.RequireDocRule): {
				option("ignore-exported", &ignoreExported), option("ignore-unexported", &ignoreUnexported),
			},
			string(model.StartWithNameRule): {option("include-unexported", &includeUnexported)},
		}
	}
	l.Apply = func() error {
		for _, d := range delegates {
			if err := d.rebuild(); err != nil {
				return err
			}
		}
		return nil
	}
	return l
}

// godoclintInspect hides godoclint's own comments from its inspector, which
// reads them for every rule, unless they are honored. The rules look its result
// up by the files of their own pass.
func godoclintInspect(run func(*analysis.Pass) (any, error)) func(*analysis.Pass) (any, error) {
	return func(pass *analysis.Pass) (any, error) {
		if honorsComments {
			return run(pass)
		}
		copied, originals := withoutComments(pass, "godoclint")
		view := new(*copied)
		// Also without originals: it takes text in a string for a comment too.
		view.ReadFile = func(name string) ([]byte, error) {
			src, err := pass.ReadFile(name)
			return suppress.WithoutGodoclint(src), err
		}
		res, err := run(view)
		if err != nil {
			return nil, err
		}
		files := res.(*model.InspectorResult).Files
		for f, original := range originals {
			if inspection, ok := files[f]; ok {
				delete(files, f)
				files[original] = inspection
			}
		}
		return res, nil
	}
}
