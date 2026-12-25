package linters

import (
	"fmt"
	"strings"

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
		}), listFlagOption("ignore-names", &a.Flags, "ignoreNames"), checkedOption(listFlagOption("ignore-decls", &a.Flags, "ignoreDecls"), varDecls))
	})
	return l
}

// varDecls requires a type after each name, or "const", without which
// varnamelen panics. It splits the value as varnamelen does: at every comma.
func varDecls(v any) error {
	decls := flagValue(v)
	if strings.TrimSpace(decls) == "" {
		return nil
	}
	for d := range strings.SplitSeq(decls, ",") {
		if d = strings.TrimSpace(d); !strings.Contains(d, " ") {
			return fmt.Errorf("%q: want a name and its type, or const and a name", d)
		}
	}
	return nil
}
