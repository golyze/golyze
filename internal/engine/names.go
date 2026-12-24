package engine

import (
	"slices"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
)

// namesPackage reports whether the rule of an issue is about the name of a
// package (see linters.Check.NamesPackage).
func namesPackage(is report.Issue) bool {
	chk, err := linters.Lookup(is.Rule)
	return err == nil && chk.NamesPackage
}

// nameFindings keeps one of the issues that such a rule has in the files of a
// package: of those with the highest level, the one in the first file. It also
// returns that level by rule, for withoutNamed. No comment has hidden an issue
// yet, so one at the issue kept hides them all.
func nameFindings(issues []report.Issue, p *load.Package, generated func(file string) bool) ([]report.Issue, map[string]string) {
	// The files that were checked can be cgo's output.
	at := func(is report.Issue) int { return slices.Index(p.Sources, is.Source.Filename) }
	best := map[string]report.Issue{}
	for _, is := range issues {
		if !namesPackage(is) || generated(is.Pos.Filename) {
			continue
		}
		b, ok := best[is.Rule]
		if !ok || is.Level != b.Level && config.AtLeast(is.Level, b.Level) || is.Level == b.Level && at(is) < at(b) {
			best[is.Rule] = is
		}
	}
	if len(best) == 0 {
		return issues, nil
	}
	levels := map[string]string{}
	for rule, is := range best {
		levels[rule] = is.Level
	}
	return slices.DeleteFunc(issues, func(is report.Issue) bool {
		b, ok := best[is.Rule]
		return ok && is.Source != b.Source
	}), levels
}

// withoutNamed leaves out the issues of an external test that the package it
// tests has too, at levels of at least theirs. That is decided in each run, as
// the cached result of the test does not depend on that package, which the
// test need not import.
func withoutNamed(issues []report.Issue, named map[string]string) []report.Issue {
	if len(named) == 0 {
		return issues
	}
	return slices.DeleteFunc(slices.Clone(issues), func(is report.Issue) bool {
		level, ok := named[is.Rule]
		return ok && config.AtLeast(level, is.Level)
	})
}
