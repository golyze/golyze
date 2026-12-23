package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"

	"github.com/golyze/golyze/internal/fix"
	"github.com/golyze/golyze/internal/report"
)

// fixFlags say which fixes a run applies.
type fixFlags struct {
	safe, suggestions, diff bool
}

func (f *fixFlags) declare(fs *flag.FlagSet) {
	fs.BoolVar(&f.safe, "fix", false, "with --diff, show what the safe fixes change")
	fs.BoolVar(&f.suggestions, "fix-suggestions", false, "with --diff, show what the safe fixes and the suggestions change")
	fs.BoolVar(&f.diff, "diff", false, "with --fix or --fix-suggestions, print a diff instead of the findings; no file is written")
}

func (f *fixFlags) check() error {
	switch on := f.safe || f.suggestions; {
	case on && !f.diff:
		return errors.New("--fix and --fix-suggestions cannot write files yet; add --diff to see the changes")
	case f.diff && !on:
		return errors.New("--diff needs --fix or --fix-suggestions")
	}
	return nil
}

// writeDiff prints what the fixes of the findings change in the files, with
// their paths relative to dir, where `git apply -p1` looks for them.
func (f *fixFlags) writeDiff(stdout, stderr io.Writer, issues []report.Issue, dir string) error {
	var fixes []*report.Fix
	for _, is := range issues {
		if fx := is.Fix(); fx != nil && is.Level != "shadow" && (fx.Safe || f.suggestions) {
			fixes = append(fixes, fx)
		}
	}
	files, left, err := fix.Apply(fixes)
	if err != nil {
		return err
	}
	if left > 0 {
		fmt.Fprintf(stderr, "golyze: %d of %d fixes overlap others and are not in the diff\n", left, len(fixes))
	}
	outside := false
	err = fix.WriteDiff(stdout, files, func(file string) string {
		if rel, err := filepath.Rel(dir, file); err == nil {
			file = rel
		}
		outside = outside || !filepath.IsLocal(file)
		return filepath.ToSlash(file)
	})
	if outside {
		fmt.Fprintln(stderr, "golyze: the diff changes files outside this directory, which git apply refuses; run golyze from a directory that holds them all")
	}
	return err
}
