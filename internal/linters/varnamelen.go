package linters

import (
	"github.com/blizzy78/varnamelen"
)

func init() { register(varnamelenLinter()) }

func varnamelenLinter() *Linter {
	a := varnamelen.NewAnalyzer()
	l := &Linter{Name: "varnamelen"}
	l.Checks = []*Check{{Name: "short-variable-name", Analyzer: a, Default: true, Doc: "Report variable names that are too short for the scope of their usage."}}
	l.Declare = sameOptions(l, func() []Option {
		return append(flagOptions(&a.Flags, map[string]string{
			"max-distance":          "maxDistance",
			"min-name-length":       "minNameLength",
			"check-receiver":        "checkReceiver",
			"check-return":          "checkReturn",
			"check-type-param":      "checkTypeParam",
			"ignore-type-assert-ok": "ignoreTypeAssertOk",
			"ignore-map-index-ok":   "ignoreMapIndexOk",
			"ignore-chan-recv-ok":   "ignoreChanRecvOk",
		}), listFlagOption("ignore-names", &a.Flags, "ignoreNames"), listFlagOption("ignore-decls", &a.Flags, "ignoreDecls"))
	})
	return l
}
