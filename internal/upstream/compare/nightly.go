package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/scheduled"
	"github.com/golyze/golyze/internal/upstream/findings"
)

// changedKey is the key of the issue about findings that changed.
const changedKey = "changed"

// maxNamed is the number of rules that the title of the issue names.
const maxNamed = 3

type nightlyOpts struct {
	plan, results string
	repos         []string // that should have been linted
	base          string   // the base commit
	out           string
}

// nightly writes report.json, see the package scheduled, to the output
// directory, and an empty file named settled when nothing is left to explain.
// Until then the next night compares with the same base: from a later one it
// would no longer see the change, and close the issue. result.json has every
// finding. It prints the comparison in Markdown.
func nightly(o nightlyOpts, stdout io.Writer) error {
	var r Result
	if err := readJSON(filepath.Join(o.plan, planFile), &r.Plan); err != nil {
		return err
	}
	summary := fmt.Sprintf("No module or copy that a linter is built from changed since %s.\n", o.base)
	if len(r.Linters) > 0 {
		inputs, err := readInputs(o.results)
		if err != nil {
			return err
		}
		expected := o.repos
		for _, t := range r.TestCode {
			expected = append(expected, t.Name)
		}
		for _, name := range expected {
			if !slices.ContainsFunc(inputs, func(in findings.Input) bool { return in.Name == name }) {
				inputs = append(inputs, findings.Unlinted(name, "the job that lints it did not finish"))
			}
		}
		if len(inputs) == 0 {
			return fmt.Errorf("%s has no results, and none is expected: nothing was linted", o.results)
		}
		r.Comparison = findings.Compare(inputs)
	}

	if err := os.MkdirAll(o.out, 0o755); err != nil {
		return err
	}
	report := scheduled.Report{
		Check: "findings", Subject: "repositories of the nightly comparison", Failed: r.unlinted(o.repos),
		Advice: "do what [CONTRIBUTING.md](" + contributing + "#the-nightly-comparison) says about it.",
	}
	r.judgeRules()
	switch {
	case len(r.Open) > 0:
		report.Issues = []scheduled.Issue{r.issue(o.base)}
	case len(report.Failed) > 0:
		// What the issue is about may be in there.
		report.Keep = []string{changedKey}
	default:
		if err := writeFile(filepath.Join(o.out, "settled"), nil); err != nil {
			return err
		}
	}
	if err := report.Write(filepath.Join(o.out, "report.json")); err != nil {
		return err
	}
	if len(r.Linters) > 0 {
		r.judgeFailures()
		summary = r.markdown()
		if err := writeJSON(filepath.Join(o.out, "result.json"), r); err != nil {
			return err
		}
	}
	_, err := io.WriteString(stdout, summary)
	return err
}

// unlinted returns the inputs that could not be linted, or not completely, once
// each.
func (r *Result) unlinted(repos []string) []scheduled.Failure {
	var out []scheduled.Failure
	add := func(input, text string) {
		// The name of upstream test code can have a space.
		key := strings.ReplaceAll(input, " ", "-")
		if i := slices.IndexFunc(out, func(o scheduled.Failure) bool { return o.Key == key }); i >= 0 {
			out[i].Error += "; " + text
			return
		}
		out = append(out, scheduled.Failure{Key: key, Error: text})
	}
	for _, f := range r.Failures {
		add(f.Input, fmt.Sprintf("golyze from the %s commit: %s", f.Build, firstLine(f.Error)))
	}
	// Upstream test code often lacks what it needs, but the repositories were
	// chosen because they type-check.
	for _, name := range repos {
		if n := r.Untyped[name]; n > 0 {
			add(name, fmt.Sprintf("%d files do not type-check, so no rule looked at them", n))
		}
	}
	return out
}

// issue describes the open rules to whoever explains them.
func (r *Result) issue(base string) scheduled.Issue {
	var b strings.Builder
	p := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	names := slices.Clone(r.Unexplained)
	var open []findings.Rule
	for _, c := range r.Changed {
		// A record does not settle a rule without a finding.
		if c.Silent() || slices.Contains(r.Unexplained, c.Name) {
			open = append(open, c)
			names = append(names, c.Name)
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	title := strings.Join(names, ", ")
	if len(names) > maxNamed {
		title = fmt.Sprintf("%d rules", len(names))
	}

	p("golyze on `main` finds something else in the `diag` repositories of the [corpus](https://github.com/golyze/golyze/blob/main/bench/README.md#groups) than at %s, the last commit without an open difference. These modules and copies changed since:\n", base)
	r.modules(p)
	p("\n## To do\n")
	r.todo(p)
	p("\nFind out why, as [CONTRIBUTING.md](%s#update-a-linter) says. Then, for each rule:\n", contributing)
	p("- **The change is right**: explain it in the file above, in a pull request that updates no linter. Only a line that is newer than the commit above counts.")
	p("- **The change is wrong**: go back to the version before, or fix the rule in golyze.")
	p("- **The rule lost all of its findings**: a line in the file does not settle that. If the rule still works, add a repository in which it finds something to the group `diag`.")
	if len(open) > 0 {
		p("\n## Findings\n")
		r.changed(open, 3, p)
	}
	p("\nThe artifact `comparison` of the latest [run](https://github.com/golyze/golyze/actions/workflows/nightly-findings.yaml) has all of them.")
	return scheduled.Issue{Key: changedKey, Title: "Explain why findings changed: " + title, Body: strings.TrimSpace(b.String())}
}
