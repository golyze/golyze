package cli

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/migrate"
	"github.com/golyze/golyze/internal/report"
)

// migrationReport prints what became of a golangci-lint configuration.
type migrationReport struct {
	*migrate.Checked
	rel func(string) string
}

// reportSection is a heading with entries, and what there is to say about each.
type reportSection struct {
	title   string
	entries []reportEntry
}

type reportEntry struct {
	text    string
	details []string
}

func (s *reportSection) add(text string, details ...string) {
	s.entries = append(s.entries, reportEntry{text, details})
}

func (s *reportSection) write(w io.Writer) {
	if len(s.entries) == 0 {
		return
	}
	fmt.Fprintf(w, "%s\n", s.title)
	for _, e := range s.entries {
		fmt.Fprintf(w, "  %s\n", e.text)
		for _, d := range e.details {
			fmt.Fprintf(w, "    %s\n", d)
		}
	}
	fmt.Fprintln(w)
}

// write prints the report. listOther, when not nil, lists the findings that
// no exclusion matches.
func (r migrationReport) write(w io.Writer, listOther func()) {
	left := reportSection{title: "Not carried over:"}
	check := reportSection{title: "Carried over, please check:"}
	unconfirmed := reportSection{title: "Carried over, but not verified, because they match no finding here:"}
	decide := reportSection{title: "Exclusions that need a decision, since golyze still reports findings they match:"}
	for _, n := range r.Settings {
		if n.Converted {
			check.add(n.Text)
		} else {
			left.add(n.Text)
		}
	}
	for _, x := range r.Exclusions {
		var missing, differs []string
		for _, n := range x.Notes {
			// The first entry of the line has the name already.
			kind, _, _ := strings.Cut(x.Name, ": ")
			text := strings.TrimPrefix(strings.TrimPrefix(n.Text, x.Name+": "), kind+": ")
			if n.Converted {
				differs = append(differs, text)
			} else {
				missing = append(missing, text)
			}
		}
		if len(x.Left) > 0 {
			decide.add(fmt.Sprintf("%s: %s", x.Name, count(len(x.Left), "finding")),
				slices.Concat([]string{r.summary(x.Left)}, missing, differs)...)
			continue
		}
		if len(missing) > 0 {
			left.add(x.Name, missing...)
		}
		switch {
		case r.Lint != nil && x.Converted && x.Matched == 0:
			unconfirmed.add(x.Name, differs...)
		case len(differs) > 0:
			check.add(x.Name, differs...)
		}
	}
	lost := reportSection{title: "No longer reported, though no exclusion matches them:"}
	for _, is := range r.Lost {
		lost.add(fmt.Sprintf("%s:%d:%d: %s (%s)", r.rel(is.Pos.Filename), is.Pos.Line, is.Pos.Column, is.Text, is.Rule))
	}
	broken := reportSection{title: "Not confirmed here, because golyze could not analyze this code:"}
	for _, text := range r.Broken {
		broken.add(text)
	}
	for _, s := range []reportSection{left, check, unconfirmed, lost, broken, decide} {
		s.write(w)
	}
	if r.Lint == nil {
		fmt.Fprintln(w, "golyze could not lint the code, so nothing here confirms what was carried over.")
		return
	}
	if listOther != nil && len(r.Other) > 0 {
		fmt.Fprintln(w, "Other findings:")
		listOther()
		fmt.Fprintln(w)
	}
	tags := "no build tags"
	if len(r.Tags) > 0 {
		tags = "build tags " + strings.Join(r.Tags, ", ")
	}
	b := r.Lint.Build
	fmt.Fprintf(w, "Checked on %s/%s with %s: module %s. On another OS or with other build tags, golyze can report other findings.\n",
		b.GOOS, b.GOARCH, tags, strings.Join(b.Modules, ", "))
	total := count(len(r.Lint.Issues), "finding")
	if len(r.Open) > 0 {
		total += fmt.Sprintf(": %d that exclusions above match, and %d other", len(r.Open), len(r.Other))
	}
	fmt.Fprintf(w, "With the converted configuration, golyze run reports %s.\n", total)
}

// summary counts findings by rule and gives the place of the first.
func (r migrationReport) summary(issues []report.Issue) string {
	rules := map[string]int{}
	for _, is := range issues {
		rules[is.Rule]++
	}
	var parts []string
	for _, id := range slices.Sorted(maps.Keys(rules)) {
		parts = append(parts, fmt.Sprintf("%s: %d", id, rules[id]))
	}
	pos := issues[0].Pos
	return fmt.Sprintf("%s (first at %s:%d:%d)", strings.Join(parts, ", "), r.rel(pos.Filename), pos.Line, pos.Column)
}

func count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

// exitCode is what `golyze run` exits with under the converted configuration,
// or 3 for any code it could not lint.
// It prints what kept the code from being linted.
func (r migrationReport) exitCode(stderr io.Writer) int {
	if r.LintErr != nil {
		fmt.Fprintln(stderr, "golyze:", r.LintErr)
		if _, ok := errors.AsType[*engine.ConfigError](r.LintErr); ok {
			return 2
		}
		return 3
	}
	for _, err := range r.Lint.Errors {
		fmt.Fprintln(stderr, "golyze:", err)
	}
	switch {
	case len(r.Lint.Errors) > 0:
		return 3
	case slices.ContainsFunc(r.Lint.Issues, func(is report.Issue) bool { return is.Level == "error" }):
		return 1
	}
	return 0
}
