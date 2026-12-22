package linters

import (
	"os"
	"strings"

	gochecksumtype "github.com/alecthomas/go-check-sumtype"
)

func init() { register(gochecksumtypeLinter()) }

func gochecksumtypeLinter() *Linter {
	a := gochecksumtype.Analyzer
	a.Name = "gochecksumtype"
	mustSetFlag(a, "default-signifies-exhaustive", "true")
	l := &Linter{Name: "gochecksumtype"}
	// golangci-lint prints paths in messages relative to the working directory.
	l.Message = func(_ *Check, msg string) string {
		if wd, err := os.Getwd(); err == nil {
			msg = strings.ReplaceAll(msg, wd+"/", "")
		}
		return msg
	}
	l.Checks = []*Check{{Name: "non-exhaustive-sumtype", Analyzer: a, Default: true}}
	l.Declare = sameOptions(l, func() []Option {
		return flagOptions(&a.Flags, map[string]string{
			"default-signifies-exhaustive": "default-signifies-exhaustive",
			"include-shared-interfaces":    "include-shared-interfaces",
		})
	})
	return l
}
