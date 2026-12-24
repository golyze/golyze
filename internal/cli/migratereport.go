package cli

import (
	"errors"
	"fmt"
	"go/token"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/migrate"
	"github.com/golyze/golyze/internal/report"
)

// migrationReport prints what became of a golangci-lint configuration.
type migrationReport struct {
	*migrate.Checked
	rel    func(string) string
	dryRun bool
	// records: migrating puts the findings into the baseline.
	records bool
	// unread is the file to write when golyze run does not read it as the
	// golyze.yaml here, so that migrating writes nothing else.
	unread string
	// covered are the modules that need a record all the same, see
	// coveredModules.
	covered map[string]string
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
		lost.add(r.finding(is))
	}
	broken := reportSection{title: "Not confirmed here, because golyze could not analyze this code:"}
	for _, text := range r.Broken {
		broken.add(text)
	}
	for _, s := range append([]reportSection{left, check, unconfirmed, lost, broken, decide}, r.comments()...) {
		s.write(w)
	}
	defer func() {
		// The command to turn them on would record for golyze.yaml.
		if r.unread != "" {
			return
		}
		fmt.Fprintf(w, "%s, %s and %s are off. They report new suppressions and weaker configuration until a person approves them. To turn them on, set the three to error in the new file, and run %s\n",
			linters.MissingBaseline, linters.NewSuppression, linters.WeakenedConfig, migrate.GuardCommand)
		for _, module := range slices.Sorted(maps.Keys(r.covered)) {
			fmt.Fprintf(w, "The record in %s covers the module in %s too, so golyze run reports %s there, whatever the new file says, until the module has a record of its own. Ask the maintainers, and then run there %s\n",
				r.rel(filepath.Join(r.covered[module], ".golyze")), r.rel(module), linters.MissingBaseline, migrate.GuardCommand)
		}
	}()
	if r.Lint == nil {
		fmt.Fprintln(w, "golyze could not lint the code, so nothing here confirms what was carried over, and suppression comments stay as they are.")
		r.leftComments(w)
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
	fmt.Fprintln(w, r.commentCount())
	r.leftComments(w)
	others := ""
	if r.Comments != nil {
		others = " Comments in files that this build leaves out stay as they are."
	}
	b := r.Lint.Build
	fmt.Fprintf(w, "Checked on %s/%s with %s: module %s. On another OS or with other build tags, golyze can report other findings.%s\n",
		b.GOOS, b.GOARCH, tags, strings.Join(b.Modules, ", "), others)
	total := count(len(r.Lint.Issues), "finding")
	if len(r.Open) > 0 {
		total += fmt.Sprintf(": %d that exclusions above match, and %d other", len(r.Open), len(r.Other))
	}
	fmt.Fprintf(w, "With the converted configuration, golyze finds %s.\n", total)
	unrecordable := slices.ContainsFunc(r.Lint.Issues, func(is report.Issue) bool { return is.Linter == "typecheck" })
	recorded := slices.ContainsFunc(r.Lint.Issues, func(is report.Issue) bool { return is.Linter != "typecheck" })
	if r.dryRun && r.records && recorded {
		except := ""
		if unrecordable {
			except = ", except errors in the code,"
		}
		fmt.Fprintf(w, "Migrating records the findings%s in a baseline, so that golyze run reports only what comes on top.\n", except)
	}
}

// comments are the sections about the suppression comments of other tools.
func (r migrationReport) comments() []reportSection {
	c := r.Comments
	if c == nil {
		return nil
	}
	of := func(title string, notes []migrate.CommentNote) reportSection {
		s := reportSection{title: title}
		for _, n := range notes {
			pos := r.pos(n.Pos)
			s.add(fmt.Sprintf("%s:%d: %s", r.rel(pos.Filename), pos.Line, strings.Join(strings.Fields(n.Text), " ")), n.Why)
		}
		return s
	}
	found := func(title string, issues []report.Issue) reportSection {
		s := reportSection{title: title}
		for _, is := range issues {
			s.add(r.finding(is))
		}
		return s
	}
	titles := []string{"Suppression comments left as they are:", "Names dropped from rewritten suppression comments:", "Suppression comments removed:"}
	if r.dryRun {
		titles = []string{"Suppression comments that would be left as they are:", "Names that would be dropped from rewritten suppression comments:", "Suppression comments that would be removed:"}
	}
	return []reportSection{
		of(titles[0], c.Left),
		of(titles[1], c.Dropped),
		of(titles[2], c.Removed),
		found("Given a comment, though no comment stood where it surely hides them:", c.Assumed),
		found("Reported again, though a comment hid them before:", c.Back),
		found("No longer reported, because a rewritten comment hides them too:", c.Hidden),
		found("New findings, because of the rewritten comments:", c.New),
	}
}

// leftComments says what the comments that stay mean for golyze run.
func (r migrationReport) leftComments(w io.Writer) {
	c := r.LeftComments
	if c.Count == 0 {
		return
	}
	pos := r.pos(c.First)
	fmt.Fprintf(w, "The Go files keep %s of other tools, the first at %s:%d. golyze does not honor them, so golyze/foreign-suppression is only at warning; set it to error once they are gone.\n",
		count(c.Count, "suppression comment"), r.rel(pos.Filename), pos.Line)
}

// writeUnread says, for a file that golyze run does not read as the
// golyze.yaml here, what was left alone and how to migrate the rest. in is
// --config as it was given.
func (r migrationReport) writeUnread(w io.Writer, dir, in string) {
	if r.unread == "" {
		return
	}
	verb := "was"
	if r.dryRun {
		verb = "would be"
	}
	fmt.Fprintf(w, "%s is not the golyze.yaml here, so no Go file %s changed and no finding %[2]s recorded.", r.unread, verb)
	if !r.dryRun {
		fmt.Fprintf(w, " golyze run --config %s shows what golyze finds with it.", baseline.ShellQuote(r.unread))
	}
	fmt.Fprintln(w)
	command, where, occupied := "golyze migrate golangci-lint", "", config.FileName
	if below, err := filepath.Rel(dir, filepath.Dir(absolute(dir, r.unread))); err == nil && filepath.Base(r.unread) == config.FileName && below != "." && filepath.IsLocal(below) {
		// It is the golyze.yaml of that directory, which has to run the
		// migration, with the same golangci-lint configuration.
		if in == "" {
			in, _ = migrate.Find(".")
		}
		if rel, err := filepath.Rel(filepath.Join(dir, below), absolute(dir, in)); err == nil {
			in = rel
		}
		fmt.Fprintf(w, "golyze run reads it for the packages in %s and below.\n", below)
		where, occupied = " in "+below, r.unread
	}
	if in != "" {
		command += " --config " + baseline.ShellQuote(in)
	}
	first := ""
	if config.Exists(absolute(dir, occupied)) {
		first = "move " + occupied + " away and "
	}
	fmt.Fprintf(w, "To migrate the comments and record the findings, %srun %s%s, without --output.\n", first, command, where)
}

// absolute is path as seen from dir.
func absolute(dir, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}

// commentCount says how many comments were rewritten.
func (r migrationReport) commentCount() string {
	c := r.Comments
	if c == nil {
		why := "--output - changes no Go file"
		if r.unread != "" {
			why = r.unread + " is not the golyze.yaml here"
		}
		return "The suppression comments of other tools stay as they are, because " + why + "."
	}
	verb := "Rewrote"
	if r.dryRun {
		verb = "Would rewrite"
	}
	if c.Total == 0 {
		return "There are no suppression comments of other tools."
	}
	return fmt.Sprintf("%s %d of %s to golyze's, in %s.", verb, c.Rewritten, count(c.Total, "suppression comment"), count(len(c.Files), "file"))
}

func (r migrationReport) finding(is report.Issue) string {
	pos := r.pos(is.Pos)
	return fmt.Sprintf("%s:%d:%d: %s (%s)", r.rel(pos.Filename), pos.Line, pos.Column, is.Text, is.Rule)
}

// pos is where a position in the files before the migration is now.
func (r migrationReport) pos(p token.Position) token.Position {
	if r.dryRun || r.Comments == nil {
		return p
	}
	return r.Comments.InFiles(p)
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
	pos := r.pos(issues[0].Pos)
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
		printError(stderr, r.LintErr)
		if _, ok := errors.AsType[*engine.ConfigError](r.LintErr); ok {
			return 2
		}
		return 3
	}
	for _, err := range r.Lint.Errors {
		printError(stderr, err)
	}
	switch {
	case len(r.Lint.Errors) > 0:
		return 3
	case slices.ContainsFunc(r.Lint.Issues, func(is report.Issue) bool { return is.Level == "error" }):
		return 1
	}
	return 0
}
