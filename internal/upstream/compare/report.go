package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/scheduled"
	"github.com/golyze/golyze/internal/upstream"
	"github.com/golyze/golyze/internal/upstream/findings"
)

// Result is what differs between two commits, and what of it nobody has judged.
type Result struct {
	Plan
	findings.Comparison
	// Open says what fails the check, in a line each.
	Open []string `json:"open,omitempty"`
	// Unexplained are the rules of Comparison.Changed and Comparison.Removed
	// without a record.
	Unexplained []string `json:"unexplained,omitempty"`
}

var errOpen = errors.New("the update changes something that golyze neither follows nor explains")

// report prints the comparison in Markdown, writes a Result to jsonFile, and
// fails with errOpen when something is open.
func report(planDir, resultsDir, jsonFile string, stdout io.Writer) error {
	var r Result
	if err := readJSON(filepath.Join(planDir, planFile), &r.Plan); err != nil {
		return err
	}
	inputs, err := readInputs(resultsDir)
	if err != nil {
		return err
	}
	if len(inputs) == 0 {
		return fmt.Errorf("%s has no results: nothing was linted", resultsDir)
	}
	r.Comparison = findings.Compare(inputs)
	r.judgePlan()
	r.judgeFailures()
	r.judgeRules()
	if jsonFile != "" {
		if err := writeJSON(jsonFile, r); err != nil {
			return err
		}
	}
	if _, err := io.WriteString(stdout, r.markdown()); err != nil {
		return err
	}
	if len(r.Open) > 0 {
		return errOpen
	}
	return nil
}

// readInputs reads the results in dir, or in a directory in it for each job.
func readInputs(dir string) ([]findings.Input, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	more, err := filepath.Glob(filepath.Join(dir, "*", "*.json"))
	if err != nil {
		return nil, err
	}
	files = append(files, more...)
	var inputs []findings.Input
	for _, f := range files {
		var in findings.Input
		if err := readJSON(f, &in); err != nil {
			return nil, err
		}
		inputs = append(inputs, in)
	}
	return inputs, nil
}

func writeJSON(name string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeFile(name, data)
}

func readJSON(name string, v any) error {
	data, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func (r *Result) open(format string, args ...any) {
	r.Open = append(r.Open, fmt.Sprintf(format, args...))
}

// judgePlan opens what is wrong with the options and the records.
func (r *Result) judgePlan() {
	for _, d := range r.Items {
		for _, p := range d.Problems {
			r.open("%s", p)
		}
	}
	for _, p := range r.Problems {
		r.open("%s", p)
	}
}

func (r *Result) judgeFailures() {
	for _, f := range r.Failures {
		r.open("%s could not be linted with golyze from the %s commit: %s", f.Input, f.Build, code(firstLine(f.Error)))
	}
}

// judgeRules opens the rules whose findings changed.
func (r *Result) judgeRules() {
	for _, c := range r.Changed {
		if c.Silent() {
			r.open("%s lost all of its %d findings: nothing shows that it still works", c.Name, c.Base)
		}
		if len(r.Explained[c.Name]) == 0 {
			r.Unexplained = append(r.Unexplained, c.Name)
		}
	}
	if len(r.Unexplained) > 0 {
		r.open("%s does not explain why the findings of these rules changed: %s", upstream.FindingsFile, strings.Join(r.Unexplained, ", "))
	}
	var lost []string
	for _, name := range r.Removed {
		if len(r.Explained[name]) == 0 {
			lost = append(lost, name)
		}
	}
	if len(lost) > 0 {
		r.open("golyze no longer has the rules %s, which users may have configured, and %s does not explain it", strings.Join(lost, ", "), upstream.FindingsFile)
		r.Unexplained = append(r.Unexplained, lost...)
	}
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

// shown is how many findings of a kind the Markdown lists for a rule. The
// summary of a job can hold 1 MiB.
const shown = 20

const contributing = "https://github.com/golyze/golyze/blob/main/CONTRIBUTING.md"

func (r *Result) markdown() string {
	var b strings.Builder
	p := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	section := func(title string) { p("\n### %s\n", title) }

	p("## Updates of linters\n")
	r.modules(p)

	if len(r.Open) > 0 {
		section("To do")
		r.todo(p)
		p("\n[CONTRIBUTING.md](%s#update-a-linter) describes the steps.", contributing)
	}

	r.items(section, p)
	r.rules(section, p)

	if len(r.Behind) > 0 {
		section("Copies of another version")
		p("golyze imports a module and has a copy of a part of it. The copy stays at its version until somebody updates it.\n")
		for _, c := range r.Behind {
			what := "none of the files that the copy covers changed"
			if len(c.Changed) > 0 {
				what = "changed upstream since: " + strings.Join(c.Changed, ", ")
			}
			if c.Reviewed != "" {
				what += fmt.Sprintf(". Reviewed up to %s: %s", c.ReviewedTo, c.Reviewed)
			}
			p("- `%s/%s` is from %s %s, and golyze imports %s: %s", upstream.CopiesDir, c.Copy, c.Module, c.Copied, c.Imported, what)
		}
	}

	section("Not verified")
	p("Linted: %s.\n", strings.Join(places(r.Inputs), ", "))
	for _, c := range r.Changes {
		if !slices.ContainsFunc(r.TestCode, func(t findings.TestCode) bool { return strings.HasPrefix(t.Name, c.Module+"@") }) {
			p("- No test code of %s was linted, so only the repositories show what changed in it", c.Module)
		}
	}
	for _, d := range r.Items {
		for _, u := range d.Unverified {
			p("- %s: %s", d.Module, u)
		}
	}
	if len(r.Unseen) > 0 {
		p("- Rules that find nothing in this code, before or after: %s", strings.Join(r.Unseen, ", "))
	}
	for _, in := range slices.Sorted(maps.Keys(r.Without)) {
		for _, linter := range r.Without[in] {
			p("- %s: without %s", in, linter)
		}
	}
	for _, in := range slices.Sorted(maps.Keys(r.Untyped)) {
		p("- %s: %d files do not type-check, so no rule looked at them", in, r.Untyped[in])
	}
	p("- Options that are not the default, other operating systems, and code that appears in none of these places")
	if len(r.Unstable) > 0 {
		p("\n<details><summary>%d findings that came and went between two runs of the same golyze are left out</summary>\n", len(r.Unstable))
		listing(p, r.Unstable, shown, true)
		p("\n</details>")
	}
	return b.String()
}

// modules lists the modules and copies that changed.
func (r *Result) modules(p func(string, ...any)) {
	p("| Module | From | To | Linters |\n|---|---|---|---|")
	for _, c := range r.Changes {
		name := c.Module
		if c.Copy != "" {
			name += ", copied to " + upstream.CopiesDir + "/" + c.Copy
		}
		to := orNone(c.Head)
		if c.Base == c.Head {
			to += ", other code"
		}
		linters := strings.Join(c.Linters, ", ")
		if len(c.Linters) > 10 {
			linters = fmt.Sprintf("%d linters", len(c.Linters))
		}
		p("| %s | %s | %s | %s |", name, orNone(c.Base), to, linters)
	}
}

// todo lists what is open, with the records to fill in.
func (r *Result) todo(p func(string, ...any)) {
	for _, o := range r.Open {
		p("- %s", o)
	}
	if len(r.Unexplained) > 0 {
		p("\nSay for each rule what changed and why that is right:\n\n```yaml\n%s```", r.suggestion())
	}
}

func orNone(version string) string {
	if version == "" {
		return "not used"
	}
	return version
}

// suggestion is the text to fill in for the rules that no record explains.
func (r *Result) suggestion() string {
	rules := map[string]map[string][]string{} // by module and version
	for _, rule := range r.Unexplained {
		linter, _, _ := strings.Cut(rule, "/")
		// A module that the linter's rules are from comes before one that it uses.
		i := slices.IndexFunc(r.Changes, func(c upstream.Change) bool {
			return slices.Contains(c.Linters, linter) && slices.ContainsFunc(r.Items, func(d upstream.ItemDifference) bool { return d.Module == c.Module })
		})
		if i < 0 {
			i = slices.IndexFunc(r.Changes, func(c upstream.Change) bool { return slices.Contains(c.Linters, linter) })
		}
		c := r.Changes[i]
		if rules[c.Module] == nil {
			rules[c.Module] = map[string][]string{}
		}
		rules[c.Module][c.To()] = append(rules[c.Module][c.To()], rule)
	}
	var b strings.Builder
	b.WriteString("modules:\n")
	for _, m := range slices.Sorted(maps.Keys(rules)) {
		fmt.Fprintf(&b, "  %s:\n", m)
		for _, version := range slices.Sorted(maps.Keys(rules[m])) {
			fmt.Fprintf(&b, "    %s:\n", version)
			for _, rule := range rules[m][version] {
				fmt.Fprintf(&b, "      %s: \"\"\n", rule)
			}
		}
	}
	return b.String()
}

func (r *Result) items(section func(string), p func(string, ...any)) {
	section("Options, flags and rules")
	none := true
	for _, d := range r.Items {
		if len(d.Added)+len(d.Removed) == 0 {
			continue
		}
		if none {
			p("| Module | Change | Item | golyze |\n|---|---|---|---|")
		}
		none = false
		for _, c := range d.Added {
			p("| %s | added | %s | %s |", d.Module, c.Item, cell(c.Golyze))
		}
		for _, c := range d.Removed {
			p("| %s | removed | %s | %s |", d.Module, c.Item, cell(c.Golyze))
		}
	}
	if none {
		p("Upstream added and removed none.")
	}
}

func (r *Result) rules(section func(string), p func(string, ...any)) {
	section("Findings")
	if len(r.Added)+len(r.Removed) > 0 {
		p("Only one of the two golyzes has these rules, so their findings are not compared. New: %s. Removed: %s.\n", list(r.Added), list(r.Removed))
	}
	if len(r.Changed) == 0 {
		p("No difference in %d rules that found something.", len(r.Seen))
		return
	}
	r.changed(r.Changed, shown, p)
}

// changed lists the rules, with up to limit findings of a kind for each.
func (r *Result) changed(rules []findings.Rule, limit int, p func(string, ...any)) {
	p("| Rule | Before | After | New | Lost | Other message | Explanation |\n|---|---|---|---|---|---|---|")
	for _, c := range rules {
		var why []string
		for _, e := range r.Explained[c.Name] {
			why = append(why, e.Reason)
		}
		p("| %s | %d | %d | %d | %d | %d | %s |", c.Name, c.Base, c.Head, len(c.New), len(c.Lost), len(c.Messages), cell(strings.Join(why, " ")))
	}
	for _, c := range rules {
		p("\n<details><summary>%s</summary>\n", c.Name)
		if len(c.New) > 0 {
			p("New:\n")
			listing(p, c.New, limit, false)
		}
		if len(c.Lost) > 0 {
			p("\nLost:\n")
			listing(p, c.Lost, limit, false)
		}
		if len(c.Messages) > 0 {
			p("\nWith another message, which `golyze migrate golangci-lint` may convert exclusions by:\n")
			for _, m := range c.Messages[:min(len(c.Messages), limit)] {
				p("- %s\n  - before: %s\n  - after: %s", where(m.Located), code(m.Text), code(m.After))
			}
			more(p, len(c.Messages)-limit)
		}
		p("\n</details>")
	}
}

// places shortens the names of upstream test code to the module, which can have
// many directories.
func places(inputs []string) []string {
	var out []string
	for _, in := range inputs {
		if at := strings.Index(in, "@"); at >= 0 {
			if end := strings.IndexAny(in[at:], "/ "); end >= 0 {
				in = in[:at+end]
			}
			in = "the test code of " + in
		}
		out = append(out, in)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func listing(p func(string, ...any), fs []findings.Located, limit int, rules bool) {
	for _, f := range fs[:min(len(fs), limit)] {
		text := code(f.Text)
		if rules {
			text = f.Rule + ": " + text
		}
		p("- %s: %s", where(f), text)
	}
	more(p, len(fs)-limit)
}

func more(p func(string, ...any), n int) {
	if n > 0 {
		p("- and %d more, which the artifact `comparison` of the run lists", n)
	}
}

func where(f findings.Located) string {
	return code(fmt.Sprintf("%s %s:%d", f.Input, f.File, f.Line))
}

// code shows text that comes from the linted code as it is, in one line.
func code(s string) string {
	return scheduled.Code(scheduled.Shorten(strings.Join(strings.Fields(s), " "), 300))
}

func cell(s string) string {
	return strings.ReplaceAll(strings.Join(strings.Fields(s), " "), "|", `\|`)
}

func list(rules []string) string {
	if len(rules) == 0 {
		return "none"
	}
	return strings.Join(rules, ", ")
}
