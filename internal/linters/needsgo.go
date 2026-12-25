package linters

// needsGo has, by check, the oldest language version for which it can report
// something, as the linters have it in their code. A check that only reports less
// with an older one is not listed.
var needsGo = map[string]string{
	"exptostd/exp-to-std":         "1.21",
	"govet/stdversion":            "1.21",
	"modernize/any":               "1.18",
	"modernize/atomictypes":       "1.19",
	"modernize/embedlit":          "1.27",
	"modernize/errorsastype":      "1.26",
	"modernize/forvar":            "1.22",
	"modernize/mapsloop":          "1.23",
	"modernize/minmax":            "1.21",
	"modernize/newexpr":           "1.26",
	"modernize/plusbuild":         "1.18",
	"modernize/rangeint":          "1.22",
	"modernize/reflecttypeassert": "1.25",
	"modernize/reflecttypefor":    "1.22",
	"modernize/slicesbackward":    "1.23",
	"modernize/slicesclip":        "1.21",
	"modernize/slicescontains":    "1.21",
	"modernize/slicessort":        "1.21",
	"modernize/stditerators":      "1.24",
	"modernize/stringscut":        "1.18",
	"modernize/stringscutprefix":  "1.20",
	"modernize/stringsseq":        "1.24",
	"modernize/testingcontext":    "1.24",
	"modernize/unsafefuncs":       "1.17",
	"modernize/waitgroupgo":       "1.25",
}

// NeedsGo returns the oldest `go` line of a module in which the check can report
// something, such as "1.25", or "" when it does not depend on that.
func (c *Check) NeedsGo() string { return needsGo[c.ID()] }
