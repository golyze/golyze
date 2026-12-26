package engine

import (
	"cmp"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/suppress"
)

// Held is a finding that golyze run leaves out. Each reason for it is there.
type Held struct {
	Issue report.Issue
	// Generated: it is in a generated file.
	Generated bool
	// Ignored is the glob of ignores that its file matches, or nil.
	Ignored *config.Glob
	// Level is that of the rule in the file, when this is off, or shadow in an
	// override, and Place where it is set.
	Level config.Level
	Place Place
	// Comment is the //golyze:ignore comment that covers it, or nil.
	Comment *suppress.Comment
}

// HeldBack sorts the findings of rule, of a run with Options.Held, by what golyze run
// does with them: those that it holds back, and why, and the others. l has the
// configurations as they are. The Rules of the run have rule first, and
// golyze/invalid-suppression.
func (r *Result) HeldBack(l *config.Lookup, rule string) (held []Held, others []report.Issue, err error) {
	files := map[string]*ast.File{}
	comments := map[string][]*suppress.Comment{}
	// The run says which comments suppress nothing. This golyze cannot tell for
	// itself: it can lack the Go rules that the IDs of a comment are checked with.
	type at struct {
		file         string
		line, column int
	}
	invalid := map[at]bool{}
	for _, is := range r.Issues {
		if is.Rule == linters.InvalidSuppression {
			invalid[at{is.Pos.Filename, is.Pos.Line, is.Pos.Column}] = true
		}
	}
	for _, is := range r.Issues {
		// The run also has the errors in the code and in the comments.
		if is.Rule != rule {
			continue
		}
		written := is.Written()
		if _, ok := files[written.Filename]; !ok {
			// A file that is no Go code has neither.
			fset := token.NewFileSet()
			f, _ := parser.ParseFile(fset, written.Filename, nil, parser.ParseComments|parser.SkipObjectResolution)
			if files[written.Filename] = f; f != nil {
				comments[written.Filename] = suppress.Parse(fset, f)
			}
		}
		c, err := l.In(filepath.Dir(written.Filename))
		if filepath.Base(is.Pos.Filename) == "go.mod" {
			c, err = l.File(l.GoModPath(filepath.Dir(is.Pos.Filename)))
		}
		if err != nil {
			return nil, nil, &ConfigError{err}
		}
		h := Held{Issue: is, Level: config.Error}
		f := files[written.Filename]
		h.Generated = f != nil && !report.IsAssembly(written.Filename) && ast.IsGenerated(f)
		if g, ok := c.IgnoredBy(is.Pos.Filename); ok {
			h.Ignored = &g
		}
		by, o := c.RuleFor(rule, is.Pos.Filename)
		off := by.Level == config.Off || by.Level == config.Shadow && o != nil
		if off {
			h.Level, h.Place = by.Level, placeOf(c, by, o)
		}
		for _, comment := range comments[written.Filename] {
			if len(comment.Problems) == 0 && !invalid[at{comment.Pos.Filename, comment.Pos.Line, comment.Pos.Column}] && comment.Covers(written.Line) && slices.ContainsFunc(comment.Rules, func(r suppress.Rule) bool { return r.ID == rule }) {
				h.Comment = comment
				break
			}
		}
		if h.Generated || h.Ignored != nil || off || h.Comment != nil {
			held = append(held, h)
		} else {
			others = append(others, is)
		}
	}
	return held, others, nil
}

// SetOption is an option of a rule that a configuration sets.
type SetOption struct {
	Name  string
	Place Place
}

// OptionsSet lists the options that the configurations of the run set for rule.
func (r *Result) OptionsSet(l *config.Lookup, rule string) ([]SetOption, error) {
	paths := r.Configs
	if l.Every() != nil {
		paths = []string{l.Every().Path}
	}
	var out []SetOption
	for _, path := range paths {
		c, err := l.File(path)
		if err != nil {
			return nil, &ConfigError{err}
		}
		add := func(rules map[string]config.Rule, o *config.Override) {
			rule := rules[rule]
			for name := range rule.Options {
				s := SetOption{name, placeOf(c, rule, o)}
				if !slices.ContainsFunc(out, func(other SetOption) bool {
					return other.Name == s.Name && other.Place.Source == s.Place.Source && other.Place.Line == s.Place.Line
				}) {
					out = append(out, s)
				}
			}
		}
		add(c.Rules, nil)
		for i := range c.Overrides {
			add(c.Overrides[i].Rules, &c.Overrides[i])
		}
	}
	slices.SortFunc(out, func(a, b SetOption) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Place.Source, b.Place.Source), a.Place.Line-b.Place.Line)
	})
	return out, nil
}

// OpensFiles says where a Go rule can open files by itself (see Explanation.Opens).
func OpensFiles(rule string) []string {
	chk, err := linters.Lookup(rule)
	if err != nil {
		return nil
	}
	return GoRulesOpening[slices.Index(GoRules, chk.Analyzer)]
}
