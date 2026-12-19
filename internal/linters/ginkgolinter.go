package linters

import (
	"github.com/nunnatsa/ginkgolinter"
)

func init() { register(ginkgolinterLinter()) }

// ginkgolinterFlags maps golangci-lint's option keys to the analyzer's flags.
var ginkgolinterFlags = map[string]string{
	"suppress-len-assertion":          "suppress-len-assertion",
	"suppress-nil-assertion":          "suppress-nil-assertion",
	"suppress-err-assertion":          "suppress-err-assertion",
	"suppress-compare-assertion":      "suppress-compare-assertion",
	"suppress-async-assertion":        "suppress-async-assertion",
	"suppress-type-compare-assertion": "suppress-type-compare-assertion",
	"forbid-focus-container":          "forbid-focus-container",
	"allow-havelen-zero":              "allow-havelen-0",
	"force-expect-to":                 "force-expect-to",
	"validate-async-intervals":        "validate-async-intervals",
	"forbid-spec-pollution":           "forbid-spec-pollution",
	"force-succeed":                   "force-succeed",
	"force-assertion-description":     "force-assertion-description",
	"force-tonot":                     "force-tonot",
}

func ginkgolinterLinter() *Linter {
	a := ginkgolinter.NewAnalyzer()
	a.Doc = "enforces standards of using ginkgo and gomega"
	l := &Linter{Name: "ginkgolinter", Checks: []*Check{{Name: "ginkgo-gomega-usage", Analyzer: a, Default: true}}}
	l.Configure = func(opts map[string]map[string]any) error {
		return setFlagOptions(a, "ginkgolinter", opts, ginkgolinterFlags)
	}
	return l
}
