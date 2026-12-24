package report

import (
	"fmt"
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
	// OtherModules are the directories of the modules below the targets,
	// which are not linted.
	OtherModules []string `json:",omitempty"`
	// NothingToLint says why each named file is not linted, when no package is.
	NothingToLint []Unlinted `json:",omitempty"`
	// Incomplete: not all that was asked for was done, and findings can be
	// missing.
	Incomplete bool `json:",omitempty"`
}

// Unlinted is a named file that a run does not lint.
type Unlinted struct{ Filename, Reason string }

// listed is how many names a line has before it gives up on the rest.
const listed = 3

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
			why = append(why, name(u.Filename)+" "+escape.Line(u.Reason))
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
		recorded := ""
		if extra.InBaseline > 0 {
			recorded = fmt.Sprintf(" and %d newly in the baseline", extra.InBaseline)
		}
		clauses = append(clauses, fmt.Sprintf("new since %s (%d existing%s not shown)", escape.Text(c.Reference.Name), c.Existing, recorded))
	case extra.InBaseline > 0:
		clauses = append(clauses, fmt.Sprintf("%d in the baseline not shown", extra.InBaseline))
	}
	if n := len(o.OtherModules); n > 0 {
		var dirs []string
		for _, d := range o.OtherModules[:min(listed, n)] {
			dirs = append(dirs, name(d))
		}
		if n > listed {
			dirs = append(dirs, "...")
		}
		clauses = append(clauses, fmt.Sprintf("not linted: %s (%s)", plural(n, "other module"), strings.Join(dirs, ", ")))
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
