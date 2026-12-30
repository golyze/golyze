package report

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/escape"
)

// The results of a run, one for each exit code.
const (
	Pass  = "pass"
	Fail  = "fail"
	Error = "error"
)

// Outcome is how a run ended: the last line of the text format, and Outcome in
// the JSON report.
type Outcome struct {
	Result string
	// Rules are the only rules whose findings the run has, or nil for all.
	Rules []string `json:",omitempty"`
	// Shadow are those of Rules at shadow, whose findings only the JSON report
	// lists.
	Shadow []string `json:",omitempty"`
	// Errors and Warnings count the findings, those that NotShown counts too.
	Errors, Warnings int
	// Packages is the number of linted package directories.
	Packages int
	// NotShown is the number of findings that a limit left out of the list.
	NotShown int `json:",omitempty"`
	NotLinted
	// NotAnalyzed are the packages that errors in the code kept the analyzers from
	// running on.
	NotAnalyzed []Unanalyzed `json:",omitempty"`
	// NothingToLint says why each named file is not linted, when no package is.
	NothingToLint []Unlinted `json:",omitempty"`
	// Incomplete: not all that was asked for was done, and findings can be
	// missing.
	Incomplete bool `json:",omitempty"`
}

// NotLinted has the directories below the targets that a run does not lint.
type NotLinted struct {
	// OtherModules are those of other modules.
	OtherModules []string `json:",omitempty"`
	// ChangedModules are those of OtherModules in which the change that a run with --new
	// is about has a file.
	ChangedModules []string `json:",omitempty"`
	// Unimportable are those that go cannot import a package from, because of
	// their names.
	Unimportable []string `json:",omitempty"`
}

// Unlinted is a named file that a run does not lint.
type Unlinted struct{ Filename, Reason string }

// Unanalyzed is a package that the analyzers did not run on, since it or one
// that it imports has errors. With TestsOnly they ran on all but its tests.
type Unanalyzed struct {
	Dir       string
	TestsOnly bool `json:",omitempty"`
}

// NotAnalyzed returns the packages of the files that the analyzers did not run on.
func NotAnalyzed(files []string) []Unanalyzed {
	testsOnly := map[string]bool{}
	for _, f := range files {
		dir := filepath.Dir(f)
		only, seen := testsOnly[dir]
		testsOnly[dir] = (only || !seen) && strings.HasSuffix(f, "_test.go")
	}
	var out []Unanalyzed
	for _, dir := range slices.Sorted(maps.Keys(testsOnly)) {
		out = append(out, Unanalyzed{dir, testsOnly[dir]})
	}
	return out
}

// listed is how many names a line has before it gives up on the rest.
const listed = 3

func first(n, most int, name func(i int) string) string {
	var names []string
	for i := range min(most, n) {
		names = append(names, name(i))
	}
	if n > most {
		names = append(names, "...")
	}
	return strings.Join(names, ", ")
}

// DescribeNotAnalyzed returns the number of the packages, with the first names.
func DescribeNotAnalyzed(packages []Unanalyzed, rel func(string) string) string {
	return fmt.Sprintf("%s (%s)", plural(len(packages), "package"), first(len(packages), listed, func(i int) string {
		name := escape.Text(rel(packages[i].Dir))
		if packages[i].TestsOnly {
			return "tests of " + name
		}
		return name
	}))
}

// Line is the outcome as the text format has it, with what extra says about
// the findings that are not listed.
func (o Outcome) Line(extra Extra, rel func(string) string) string {
	name := func(path string) string { return escape.Text(rel(path)) }
	var counts []string
	if o.Errors > 0 {
		counts = append(counts, plural(o.Errors, "error"))
	}
	if o.Warnings > 0 {
		counts = append(counts, plural(o.Warnings, "warning"))
	}
	var what string
	switch {
	case o.Incomplete && o.Packages == 0 && len(counts) == 0:
		return "golyze: " + o.Result + ": the run did not finish"
	case o.Packages == 0 && len(counts) == 0 && len(o.NothingToLint) > 0:
		var why []string
		for _, u := range o.NothingToLint[:min(listed, len(o.NothingToLint))] {
			why = append(why, name(u.Filename)+" "+escape.Text(u.Reason))
		}
		if n := len(o.NothingToLint) - listed; n > 0 {
			why = append(why, fmt.Sprintf("and %d more", n))
		}
		what = "nothing to lint: " + strings.Join(why, ", ")
	default:
		if len(counts) == 0 {
			counts = []string{"0 findings"}
		}
		what = strings.Join(counts, ", ") + " in " + plural(o.Packages, "package")
	}
	clauses := []string{"golyze: " + o.Result + ": " + what}
	if len(o.Rules) > 0 {
		var rules []string
		for _, id := range o.Rules {
			if slices.Contains(o.Shadow, id) {
				id += " (at shadow)"
			}
			rules = append(rules, escape.Line(id))
		}
		clauses = append(clauses, "only "+strings.Join(rules, ", "))
	}
	if o.Incomplete {
		clauses = append(clauses, "not all code could be analyzed")
	}
	if o.NotShown > 0 {
		clauses = append(clauses, fmt.Sprintf("%d not shown", o.NotShown))
	}
	switch c := extra.Changes; {
	case c != nil:
		clauses = append(clauses, fmt.Sprintf("new since %s (%d existing not shown)", escape.Text(c.Reference.Name), c.Existing))
	case extra.InBaseline > 0:
		clauses = append(clauses, fmt.Sprintf("%d in the baseline not shown", extra.InBaseline))
	}
	if len(o.NotAnalyzed) > 0 {
		clauses = append(clauses, "not analyzed because of errors: "+DescribeNotAnalyzed(o.NotAnalyzed, rel))
	}
	var left []string
	leave := func(dirs []string, most int, one, several string) {
		n, what := len(dirs), several
		switch n {
		case 0:
			return
		case 1:
			what = one
		}
		left = append(left, fmt.Sprintf("%d %s (%s)", n, what, first(n, most, func(i int) string { return name(dirs[i]) })))
	}
	// All of them: the code of the change is what the run was to check.
	leave(o.ChangedModules, len(o.ChangedModules), "changed module", "changed modules")
	leave(slices.DeleteFunc(slices.Clone(o.OtherModules), func(m string) bool { return slices.Contains(o.ChangedModules, m) }), listed, "other module", "other modules")
	leave(o.Unimportable, listed, "directory that go cannot import", "directories that go cannot import")
	if len(left) > 0 {
		clauses = append(clauses, "not linted: "+strings.Join(left, ", "))
	}
	return strings.Join(clauses, "; ")
}

func plural(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

// Limit keeps the first limit findings that are listed, or all of them when
// limit is 0, and tells how many it left out. Those at shadow, which only the
// JSON report has, count for neither.
func Limit(issues []Issue, limit int) (kept []Issue, left int) {
	if limit <= 0 {
		return issues, 0
	}
	n := 0
	kept = []Issue{}
	for _, is := range issues {
		if is.Level != "shadow" {
			if n == limit {
				left++
				continue
			}
			n++
		}
		kept = append(kept, is)
	}
	return kept, left
}
