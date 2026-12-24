package linters

import (
	"path/filepath"
	"strings"

	gochecksumtype "github.com/alecthomas/go-check-sumtype"
	"golang.org/x/tools/go/analysis"
)

func init() { register(gochecksumtypeLinter()) }

func gochecksumtypeLinter() *Linter {
	a := gochecksumtype.Analyzer
	a.Name = "gochecksumtype"
	mustSetFlag(a, "default-signifies-exhaustive", "true")
	run := a.Run
	a.Run = func(pass *analysis.Pass) (any, error) {
		root := moduleRoot(pass)
		view := *pass
		view.Report = func(d analysis.Diagnostic) {
			d.Message = placeSumType(d.Message, root)
			pass.Report(d)
		}
		return run(&view)
	}
	l := &Linter{Name: "gochecksumtype"}
	l.Checks = []*Check{{Name: "non-exhaustive-sumtype", Analyzer: a, Default: true}}
	l.Declare = sameOptions(l, func() []Option {
		return flagOptions(&a.Flags, map[string]string{
			"default-signifies-exhaustive": "default-signifies-exhaustive",
			"include-shared-interfaces":    "include-shared-interfaces",
		})
	})
	return l
}

// placeSumType rewrites the "(from file:line:column)" of a message.
func placeSumType(message, root string) string {
	before, rest, ok := strings.Cut(message, "(from ")
	at, after, closed := strings.Cut(rest, "): ")
	if !ok || !closed {
		return message
	}
	file := at
	// A //line directive without a column leaves only the line.
	for range 2 {
		if i := strings.LastIndexByte(file, ':'); i >= 0 && strings.Trim(file[i+1:], "0123456789") == "" {
			file = file[:i]
		}
	}
	name := strings.TrimPrefix(Place(file), root+string(filepath.Separator))
	return before + "(from " + name + at[len(file):] + "): " + after
}
