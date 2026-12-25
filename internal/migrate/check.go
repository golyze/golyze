package migrate

import (
	"errors"
	"fmt"
	"go/ast"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/suppress"
)

// Checked is a conversion compared with the exclusions by linting.
type Checked struct {
	*Result
	// Lint is the run with the converted configuration and the rewritten
	// comments, or nil after LintErr, which then leaves the conversion as
	// Convert makes it. Its findings stand where the files on disk have them.
	Lint    *engine.Result
	LintErr error
	// Comments is nil when they were left alone.
	Comments *Comments
	// LeftComments are why golyze/foreign-suppression is only a warning.
	LeftComments LeftComments
	// Exclusions are the exclusions of the configuration.
	Exclusions []Exclusion
	// Settings are the notes that are about no single exclusion.
	Settings []Note
	// Open are the issues of Lint that an exclusion matches, and Other the
	// rest.
	Open, Other []report.Issue
	// Lost are issues that no exclusion matches and Lint no longer reports, for
	// another reason than a single converted exclusion.
	Lost []report.Issue
	// Broken describes the code that some run could not analyze, where nothing
	// confirms the conversion.
	Broken []string
}

// Exclusion is what became of one exclusion.
type Exclusion struct {
	Name  string
	Notes []Note
	// Converted: golyze.yaml hides something for it.
	Converted bool
	// Matched counts the issues it matches when nothing is excluded.
	Matched int
	// Left are those that golyze still reports.
	Left []report.Issue
}

// Lint is a run of golyze that Check asks for.
type Lint struct {
	YAML []byte // the content of golyze.yaml in Options.OutDir
	// HonorForeign and Overlay are as in engine.Options.
	HonorForeign bool
	Overlay      map[string][]byte
}

// Check converts a configuration and compares by linting what the result
// hides with what the exclusions hide, both with the suppression comments of
// other tools honored. Where the result hides an issue that no
// exclusion matches, the rule stays on, or the option goes without the value.
// Unless o.KeepComments, it also plans what the suppression comments of other
// tools become, and compares again.
func Check(g *Golangci, o Options, lint func(Lint) (*engine.Result, error)) (*Checked, error) {
	base := basePath(g, o, func(string, ...any) {})
	paths, err := newPathGlobs(o, base)
	if err != nil {
		return nil, err
	}
	ex := g.Linters.Exclusions
	m, err := newMatcher(ex, base)
	if err != nil {
		return nil, err
	}
	c := &checker{Matcher: m, out: o.OutDir, before: map[place][]found{}, undo: map[claim]string{}}
	adjust := adjustment{undo: c.undo}
	var plain *Result
	if len(ex.Paths)+len(ex.PathsExcept)+len(ex.Rules)+len(ex.Presets) > 0 {
		if plain, err = convert(g, o, paths, adjustment{without: true}); err != nil {
			return nil, err
		}
		// Convert reports an exclusion that cannot be read before the code is linted.
		if _, err := convert(g, o, paths, adjust); err != nil {
			return nil, err
		}
		r, err := lint(Lint{YAML: plain.YAML, HonorForeign: true})
		if err != nil {
			return c.unchecked(g, o, paths, err)
		}
		c.all = c.unique(r.All)
		c.note(r)
		for _, f := range c.all {
			at := placeOf(f.Issue)
			c.before[at] = append(c.before[at], f)
		}
		adjust.names, adjust.handled = c.names(), c.handled(ex)
	}
	for {
		res, err := convert(g, o, paths, adjust)
		if err != nil {
			return nil, err
		}
		// What hides an issue whatever the options needs no run to find.
		if whole, _ := c.blame(res.claims, c.unmatched(), false); c.undoAll(whole) {
			continue
		}
		r, err := lint(Lint{YAML: res.YAML, HonorForeign: true})
		if err != nil {
			return c.unchecked(g, o, paths, err)
		}
		left := c.unique(r.All)
		still := c.reported(left)
		hidden, unsure := c.blame(res.claims, slices.DeleteFunc(c.unmatched(), still), true)
		// Tests that are not loaded change what golyze reports in other files.
		if res.skipsTests && !adjust.loadTests && (len(unsure) > 0 || c.reportsMore(left)) {
			adjust.loadTests = true
			continue
		}
		if c.undoAll(hidden) {
			continue
		}
		c.note(r)
		var comments *Comments
		if o.KeepComments {
			r, err = lint(Lint{YAML: res.YAML})
		} else {
			comments, r, err = c.rewriteComments(res, r, lint)
		}
		if errors.As(err, new(changedError)) {
			return nil, err
		}
		if err != nil {
			return c.unchecked(g, o, paths, err)
		}
		rule, err := newForeignRule(o, res.YAML)
		if err != nil {
			return nil, err
		}
		foreign, err := rule.comments(comments)
		if err != nil {
			return nil, err
		}
		level := config.Error
		if foreign.Count > 0 {
			level, adjust.foreignLeft = config.Warning, true
			if res, err = convert(g, o, paths, adjust); err != nil {
				return nil, err
			}
		}
		r = rule.results(r, level)
		out := c.checked(res, r, c.unique(r.All))
		out.Comments, out.LeftComments = comments, foreign
		for _, f := range unsure {
			out.Lost = append(out.Lost, f.Issue)
		}
		return out, nil
	}
}

// checker compares the issues without any exclusion, all, with those of a
// conversion.
type checker struct {
	*Matcher
	out string // the directory of golyze.yaml
	all []found
	// before has them by place. An option can change the message of what is
	// still reported, as revive's unused-parameter gives its configuration.
	before map[place][]found
	undo   map[claim]string
	// broken is the code that a run could not analyze.
	broken []string
}

// found is an issue and the exclusions that match it, by index in entries.
type found struct {
	report.Issue
	by []int
}

type place struct {
	rule, file   string
	line, column int
}

type issueID struct {
	place
	text string
}

func placeOf(is report.Issue) place {
	return place{is.Rule, is.Pos.Filename, is.Pos.Line, is.Pos.Column}
}

func idOf(is report.Issue) issueID { return issueID{placeOf(is), is.Text} }

func (c *checker) found(is report.Issue) found {
	f := found{Issue: is}
	before := c.before[placeOf(is)]
	finding := Finding{File: is.Pos.Filename, Line: is.Pos.Line, Linter: is.Linter, Text: is.Text}
	same := slices.IndexFunc(before, func(b found) bool { return b.Text == is.Text })
	switch {
	case len(before) > 0:
		// The texts of the exclusions are about the message without them.
		f.by = before[max(same, 0)].by
	case is.Rule == linters.UnusedSuppression || is.Rule == linters.SuppressionReason:
		finding.Linter = nolintLinter
		f.by = c.by(finding)
	case is.Linter == "typecheck" || report.AboutGolyze(is.Linter, is.Rule):
		// Only a path hides code that does not compile and what is wrong with
		// golyze's own comments.
		f.by = slices.DeleteFunc(c.by(finding), func(i int) bool { return i >= c.paths })
	default:
		f.by = c.by(finding)
	}
	return f
}

// unique drops the repetitions, which come from packages that are checked with
// and without their tests.
func (c *checker) unique(issues []report.Issue) []found {
	seen := map[issueID]bool{}
	var out []found
	issues = slices.Clone(issues)
	report.Sort(issues)
	for _, is := range issues {
		if id := idOf(is); !seen[id] {
			seen[id] = true
			out = append(out, c.found(is))
		}
	}
	return out
}

// reported returns what tells whether a list still has an issue, if only with
// another message.
func (c *checker) reported(list []found) func(found) bool {
	ids, changed := map[issueID]bool{}, map[place]bool{}
	for _, f := range list {
		ids[idOf(f.Issue)] = true
		at := placeOf(f.Issue)
		if !slices.ContainsFunc(c.before[at], func(b found) bool { return b.Text == f.Text }) {
			changed[at] = true
		}
	}
	return func(f found) bool { return ids[idOf(f.Issue)] || changed[placeOf(f.Issue)] }
}

// names are the names that options can take for the issues here.
func (c *checker) names() map[string][]string {
	names := map[string]map[string]bool{"errcheck/unchecked-error": {}, "staticcheck/SA1019": {}}
	for _, f := range c.all {
		switch {
		case f.About != "":
			names[f.Rule][f.About] = true
		case f.Rule == "staticcheck/SA1019":
			names[f.Rule][deprecatedSymbol(f.Issue)] = true
		}
	}
	out := map[string][]string{}
	for id, set := range names {
		out[id] = slices.Sorted(maps.Keys(set))
	}
	return out
}

// handled are the functions for adjustment.handled.
func (c *checker) handled(ex Exclusions) []string {
	i := slices.Index(ex.Presets, "std-error-handling")
	if i < 0 {
		return nil
	}
	preset := len(c.entries) - len(ex.Presets) + i
	named, reported := map[string]bool{}, map[string]bool{}
	for _, f := range c.all {
		if f.About != "" {
			named[f.About] = named[f.About] || slices.Contains(f.by, preset)
			reported[f.About] = reported[f.About] || len(f.by) == 0
		}
	}
	maps.DeleteFunc(named, func(name string, matches bool) bool { return !matches || reported[name] })
	return slices.Sorted(maps.Keys(named))
}

// unmatched are the issues that no exclusion matches.
func (c *checker) unmatched() []found {
	return slices.DeleteFunc(slices.Clone(c.all), func(f found) bool { return len(f.by) > 0 })
}

// without returns the issues of a list that another does not have.
func without(list, other []found) []found {
	has := map[issueID]bool{}
	for _, f := range other {
		has[idOf(f.Issue)] = true
	}
	return slices.DeleteFunc(slices.Clone(list), func(f found) bool { return has[idOf(f.Issue)] })
}

// aboutCode returns the issues of a run but for those of
// golyze/foreign-suppression, which are about the comments themselves.
func (c *checker) aboutCode(issues []report.Issue) []found {
	return slices.DeleteFunc(c.unique(issues), func(f found) bool { return f.Rule == linters.ForeignSuppression })
}

// rewriteComments plans the comments, given the run with the conversion that
// honors them, and returns the run with the planned files.
func (c *checker) rewriteComments(res *Result, first *engine.Result, lint func(Lint) (*engine.Result, error)) (*Comments, *engine.Result, error) {
	all, err := lint(Lint{YAML: res.YAML})
	if err != nil {
		return nil, nil, err
	}
	visible := c.aboutCode(first.All)
	hidden := without(c.aboutCode(all.All), visible)
	needed, fixed := map[string]bool{}, map[string]string{}
	for _, f := range hidden {
		needed[f.Written().Filename] = true
	}
	was := map[string]engine.File{}
	for _, f := range first.Linted() {
		was[f.Path] = f
	}
	configs := config.Nearest(nil)
	sources, partial := map[string]*goSource{}, false
	for _, f := range all.Linted() {
		path := f.Path
		src, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, err
		}
		// What only one of the runs reports must be hidden by a comment, not
		// come from an edit between them.
		if !f.Holds(src) || !was[path].Holds(src) {
			return nil, nil, changedError{path}
		}
		partial = partial || !f.Analyzed || !was[path].Analyzed
		if !needed[path] && !suppress.MayHoldForeign(src) && slices.Equal(linters.GosecTags(), []string{suppress.GosecTag}) {
			continue
		}
		// A file with a syntax error is reported by the runs.
		if s, err := parseSource(path, src); err == nil && !ast.IsGenerated(s.file) {
			s.readComments()
			sources[path] = s
		}
		if info, err := os.Lstat(path); err != nil {
			return nil, nil, err
		} else if !info.Mode().IsRegular() {
			fixed[path] = "the file is a symbolic link"
		} else if own := c.rel(configs.Path(filepath.Dir(path))); filepath.IsLocal(own) && strings.Contains(own, "/") {
			fixed[path] = own + " applies to this file, not the converted configuration"
		} else if !f.Analyzed || !was[path].Analyzed {
			fixed[path] = "golyze could not analyze its package"
		} else if len(first.Errors)+len(all.Errors) > 0 {
			// They need not name every package they are about.
			fixed[path] = "golyze could not analyze all packages"
		}
	}
	keepUnsure := func(s *goSource) {
		for _, c := range s.comments {
			if partial && slices.ContainsFunc(c.readings, func(f suppress.Foreign) bool { return anywhere(f.Reader) && isOn(f.Reader, res.enabled) }) {
				c.keep = "it can be about code that golyze could not analyze"
			}
		}
	}
	for _, s := range sources {
		keepUnsure(s)
	}
	var comments *Comments
	for held := map[commentAt]string{}; ; {
		comments = rewrite(sources, fixed, held, res.enabled, visible, hidden)
		if len(comments.keep) == 0 {
			break
		}
		maps.Copy(held, comments.keep)
		for path, s := range sources {
			if sources[path], err = parseSource(path, s.src); err != nil {
				return nil, nil, err
			}
			sources[path].readComments()
			keepUnsure(sources[path])
		}
	}
	if len(comments.Files) > 0 {
		if all, err = lint(Lint{YAML: res.YAML, Overlay: comments.Files}); err != nil {
			return nil, nil, err
		}
	}
	comments.compare(visible, hidden, c.aboutCode(comments.onDisk(all.All)))
	after := *all
	after.Issues, after.All = comments.onDisk(all.Issues), comments.onDisk(all.All)
	return comments, &after, nil
}

// changedError is about a file that was edited during the check, whose results
// then are of no use.
type changedError struct{ path string }

func (e changedError) Error() string {
	return e.path + " changed while golyze was working; run it again"
}

// blame finds the claims that hide the issues. Those that no claim surely
// hides are unsure, and count for every value of their rule's option. Without
// options, it looks only at the claims that hide everything in their files.
func (c *checker) blame(claims []claimIn, hidden []found, options bool) (more map[claim][]found, unsure []found) {
	more = map[claim][]found{}
	files := make([][]config.Glob, len(claims))
	for i, x := range claims {
		// They are compiled already once, by the comparison with the files.
		files[i], _ = config.CompileGlobs(x.files)
	}
	for _, f := range hidden {
		var certain, maybe []claim
		file := c.rel(f.Pos.Filename)
		for i, x := range claims {
			switch {
			case x.rule != "" && x.rule != f.Rule || len(files[i]) > 0 && !config.MatchAny(files[i], file):
			case x.value == "":
				certain = append(certain, x.claim)
			case options:
				covers := ignoreOptionOf(x.rule).covers
				if covers != nil && covers(x.value, f.Issue) {
					certain = append(certain, x.claim)
				}
				maybe = append(maybe, x.claim)
			}
		}
		if len(certain) == 0 {
			unsure = append(unsure, f)
			certain = maybe
		}
		for _, x := range certain {
			more[x] = append(more[x], f)
		}
	}
	return more, unsure
}

// undoAll undoes the claims, and reports whether there are any.
func (c *checker) undoAll(more map[claim][]found) bool {
	for x, list := range more {
		what := "a finding that no exclusion matches, at "
		if len(list) > 1 {
			what = fmt.Sprintf("%d findings that no exclusion matches, the first at ", len(list))
		}
		c.undo[x] = what + c.describe(list[0].Issue)
	}
	return len(more) > 0
}

func (c *checker) rel(file string) string {
	if rel, err := filepath.Rel(c.out, file); err == nil {
		return filepath.ToSlash(rel)
	}
	return file
}

func (c *checker) describe(is report.Issue) string {
	return fmt.Sprintf("%s:%d: %s", c.rel(is.Pos.Filename), is.Pos.Line, strings.TrimSpace(report.RelativeText(is, c.rel)))
}

// reportsMore says whether a run reports what the one without exclusions does
// not. An unused comment is none of that: golangci-lint too reports it once an
// exclusion hides the issue it was for.
func (c *checker) reportsMore(left []found) bool {
	return slices.ContainsFunc(left, func(f found) bool {
		return f.Rule != linters.UnusedSuppression && len(c.before[placeOf(f.Issue)]) == 0
	})
}

// note collects the code that a run could not analyze.
func (c *checker) note(r *engine.Result) {
	add := func(text string) {
		if !slices.Contains(c.broken, text) {
			c.broken = append(c.broken, text)
		}
	}
	for _, err := range r.Errors {
		add(err.Error())
	}
	files := map[string]bool{}
	for _, is := range r.All {
		if is.Linter == "typecheck" && !files[is.Pos.Filename] {
			files[is.Pos.Filename] = true
			if !c.excludesAll(filepath.Dir(is.Pos.Filename)) {
				add(c.describe(is))
			}
		}
	}
}

// excludesAll reports whether paths exclude every Go file of a directory. A
// file that does not compile keeps the others of its package from being
// analyzed even where it is excluded itself.
func (c *checker) excludesAll(dir string) bool {
	files, err := os.ReadDir(dir)
	return err == nil && !slices.ContainsFunc(files, func(file os.DirEntry) bool {
		by := c.by(Finding{File: filepath.Join(dir, file.Name())})
		return filepath.Ext(file.Name()) == ".go" && !slices.ContainsFunc(by, func(i int) bool { return i < c.paths })
	})
}

// unchecked is the conversion without a comparison.
func (c *checker) unchecked(g *Golangci, o Options, paths *pathGlobs, err error) (*Checked, error) {
	res, convErr := convert(g, o, paths, adjustment{})
	if convErr != nil {
		return nil, convErr
	}
	// A configuration that cannot be read is already the error of the run.
	var left LeftComments
	if rule, err := newForeignRule(o, res.YAML); err == nil {
		left, _ = rule.comments(nil)
	}
	if left.Count > 0 {
		if res, convErr = convert(g, o, paths, adjustment{foreignLeft: true}); convErr != nil {
			return nil, convErr
		}
	}
	out := c.checked(res, nil, nil)
	out.LintErr, out.LeftComments = err, left
	return out, nil
}

func (c *checker) checked(res *Result, r *engine.Result, left []found) *Checked {
	out := &Checked{Result: res, Lint: r, Broken: c.broken}
	for i, e := range c.entries {
		x := Exclusion{Name: e.name}
		for _, n := range res.Notes {
			if n.entry == i {
				x.Notes = append(x.Notes, n)
			}
		}
		x.Converted = slices.ContainsFunc(res.claims, func(c claimIn) bool { return c.entry == i })
		for _, f := range c.all {
			if slices.Contains(f.by, i) {
				x.Matched++
			}
		}
		for _, f := range left {
			if slices.Contains(f.by, i) {
				x.Left = append(x.Left, f.Issue)
			}
		}
		if len(x.Notes) > 0 || x.Converted || x.Matched > 0 {
			out.Exclusions = append(out.Exclusions, x)
		}
	}
	for _, n := range res.Notes {
		if n.entry < 0 {
			out.Settings = append(out.Settings, n)
		}
	}
	if r != nil {
		for _, is := range r.Issues {
			if len(c.found(is).by) > 0 {
				out.Open = append(out.Open, is)
			} else {
				out.Other = append(out.Other, is)
			}
		}
	}
	return out
}
