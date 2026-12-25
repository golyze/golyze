// Package report turns analyzer diagnostics into the issues golyze prints:
// it drops what the configuration excludes, applies suppressions, and
// formats the rest.
package report

import (
	"cmp"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/suppress"
)

// Issue is one diagnostic as printed.
type Issue struct {
	Rule   string
	Linter string
	Level  string
	Text   string
	Hint   string
	Pos    token.Position
	// End is the first byte after the finding, in the file of Pos. It is zero
	// when the rule gives none.
	End End
	// Order is the rank of the check, and what comes first within one
	// diagnostic or list of errors. It decides which issue survives when only
	// one per line is kept, before the column and the text do. The order in which
	// a linter reports is no part of it, since some range over a map.
	Order [2]int
	// Source is where the finding stands in its file as written, when a //line
	// directive puts Pos on another line. Filter clears it otherwise, to keep
	// it out of the cache.
	Source token.Position
	// Place is what the baseline knows the finding by.
	Place Place
	// About is the full name of the function an errcheck issue is about, whose
	// message gives the call as the source writes it.
	About string
	// CgoFailed: the package was not analyzed because cgo failed on it or on one
	// that it needs. No comparison with older code may leave the issue out.
	CgoFailed bool

	fix *Fix // see SetFix
}

// End is where a finding ends: a line, and a column that counts bytes from 1.
type End struct{ Line, Column int }

// Place says in which code a finding is without a line number.
type Place struct {
	// Dir is the directory of the file as written.
	Dir string
	// Decl is the declaration, as baseline.Decls names it.
	Decl string
	// ExternalTest: the file is of the external test package.
	ExternalTest bool
}

// Written is where the issue stands in its file as written.
func (is Issue) Written() token.Position {
	if is.Source.Filename != "" {
		return is.Source
	}
	return is.Pos
}

// OwnLinter is the linter of golyze's own rules.
const OwnLinter = "golyze"

// codeRules are those of them that look at code. Comments and ignores hide
// their issues like those of any linter.
var codeRules = map[string]bool{"golyze/nil-wrap": true, "golyze/lost-write": true, "golyze/late-header": true, "golyze/new-pointer-comparison": true, "golyze/scanner-err-in-loop": true, "golyze/local-time-as-utc": true}

// AboutGolyze reports whether a rule is about golyze's comments or
// configuration. All issues of such rules are shown, however many share a line.
func AboutGolyze(linter, rule string) bool { return linter == OwnLinter && !codeRules[rule] }

func (is Issue) aboutGolyze() bool { return AboutGolyze(is.Linter, is.Rule) }

// Generated says which files count as generated.
type Generated int

const (
	// GeneratedStrict matches only the `// Code generated ... DO NOT EDIT.`
	// header of the Go convention, which is also golangci-lint's default.
	GeneratedStrict Generated = iota
	GeneratedOff
)

// Processor filters issues the way golangci-lint's processors do, so that
// differential tests compare like with like.
type Processor struct {
	Generated Generated
	// Nolint honors golangci-lint's //nolint comments, for a comparison with
	// golangci-lint.
	Nolint bool
	// UniqByLine keeps one issue per line, as golangci-lint does by default:
	// one with the highest level there. It leaves alone the issues at shadow and
	// those about golyze (see AboutGolyze).
	UniqByLine bool
	// Files gives already-parsed files by name, to avoid parsing again.
	Files map[string]*ast.File
	Fset  *token.FileSet
	// ReadFile reads the others; nil reads them from the disk.
	ReadFile func(string) ([]byte, error)
	// Aliases maps a //nolint linter name to the linter it means.
	Aliases map[string]string
	// Ignore says whether a //golyze:ignore comment covers an issue. It is
	// asked about every issue such a comment could hide, also when a
	// golangci-lint comment covers it, so it learns which comments are used.
	Ignore func(Issue) bool
	// Place finds the Place of a position in a file as written; nil finds none.
	Place func(token.Position) Place

	generated map[string]bool
	ranges    map[string][]nolintRange
}

// Process filters and sorts issues.
func (p *Processor) Process(issues []Issue) []Issue {
	return p.Finish(p.Filter(issues))
}

// ShowsIn reports whether golyze shows issues in a file: a Go file, or go.mod,
// the one other file whose issues golangci-lint keeps.
func ShowsIn(filename string) bool {
	return strings.HasSuffix(filename, ".go") || filepath.Base(filename) == "go.mod"
}

// Filter drops issues outside Go files and go.mod, in generated files, and under
// suppression comments. It works per issue, so the issues of one package can be
// filtered alone and kept.
func (p *Processor) Filter(issues []Issue) []Issue {
	if p.ranges == nil {
		p.ranges = map[string][]nolintRange{}
	}
	out := issues[:0]
	for _, is := range issues {
		if !ShowsIn(is.Pos.Filename) {
			continue
		}
		if p.Generated != GeneratedOff && p.IsGenerated(is.Pos.Filename) {
			continue
		}
		// Not short-circuited: a comment counts as used also when one of the
		// other kind covers the same issue.
		ignored := p.ignored(is)
		if p.Nolint && p.suppressed(is) || ignored {
			continue
		}
		out = append(out, p.keep(is))
	}
	return out
}

// keep turns what only a file as written tells into what the cache holds.
func (p *Processor) keep(is Issue) Issue {
	if p.Place != nil {
		is.Place = p.Place(is.Written())
	}
	if is.Source.Filename == is.Pos.Filename && is.Source.Line == is.Pos.Line {
		is.Source = token.Position{}
	}
	return is
}

func (p *Processor) ignored(is Issue) bool {
	return p.Ignore != nil && !is.aboutGolyze() && p.Ignore(is)
}

// Finish keeps one issue per line when UniqByLine, across all packages, and
// sorts. Issues to hide must be gone before, or they hide others on their
// lines.
func (p *Processor) Finish(issues []Issue) []Issue {
	var unlimited, out []Issue
	for _, is := range issues {
		if is.aboutGolyze() || is.Level == config.Shadow.String() {
			unlimited = append(unlimited, is)
		} else {
			out = append(out, is)
		}
	}
	if p.UniqByLine {
		type fl struct {
			file string
			line int
		}
		best := map[fl]int{}
		for i, is := range out {
			k := fl{is.Pos.Filename, is.Pos.Line}
			if j, ok := best[k]; !ok || wins(is, out[j]) {
				best[k] = i
			}
		}
		uniq := make([]Issue, 0, len(best))
		for i, is := range out {
			if best[fl{is.Pos.Filename, is.Pos.Line}] == i {
				uniq = append(uniq, is)
			}
		}
		out = uniq
	}
	out = append(out, Distinct(unlimited)...)
	Sort(out)
	return out
}

// wins reports whether a is kept, and not b, when they share a line.
func wins(a, b Issue) bool {
	if a.Level != b.Level {
		return config.AtLeast(a.Level, b.Level)
	}
	return cmp.Or(slices.Compare(a.Order[:], b.Order[:]), cmp.Compare(a.Pos.Column, b.Pos.Column),
		cmp.Compare(a.Text, b.Text), cmp.Compare(a.Hint, b.Hint)) < 0
}

// OnlyRules returns the issues of the named rules, or all of them when none is
// named. Syntax and type errors stay, since no rule can run on such a package.
// Those to hide must go before Finish, or they hide others on their lines.
func OnlyRules(issues []Issue, rules []string) []Issue {
	if rules == nil {
		return issues
	}
	return slices.DeleteFunc(slices.Clone(issues), func(is Issue) bool {
		return is.Linter != "typecheck" && !slices.Contains(rules, is.Rule)
	})
}

// Distinct sorts issues and drops repeated ones, which the variants of a
// package report about the files they share.
func Distinct(issues []Issue) []Issue {
	seen := map[Issue]bool{}
	out := make([]Issue, 0, len(issues))
	for _, is := range issues {
		k := is
		// A variant can have other errors before the same one.
		k.Order, k.Pos.Offset, k.End, k.fix = [2]int{}, 0, End{}, nil
		if !seen[k] {
			seen[k] = true
			out = append(out, is)
		}
	}
	Sort(out)
	return out
}

// Sort orders issues by position, then rule and text.
func Sort(issues []Issue) {
	sort.SliceStable(issues, func(i, j int) bool {
		a, b := issues[i], issues[j]
		if a.Pos.Filename != b.Pos.Filename {
			return a.Pos.Filename < b.Pos.Filename
		}
		if a.Pos.Line != b.Pos.Line {
			return a.Pos.Line < b.Pos.Line
		}
		if a.Pos.Column != b.Pos.Column {
			return a.Pos.Column < b.Pos.Column
		}
		if a.Rule != b.Rule {
			return a.Rule < b.Rule
		}
		return a.Text < b.Text
	})
}

func (p *Processor) file(name string) (*ast.File, *token.FileSet) {
	if f := p.Files[name]; f != nil {
		return f, p.Fset
	}
	read := p.ReadFile
	if read == nil {
		read = os.ReadFile
	}
	src, err := read(name)
	if err != nil {
		return nil, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, nil
	}
	return f, fset
}

// IsGenerated reports whether the file is generated code.
func (p *Processor) IsGenerated(name string) bool {
	if p.generated == nil {
		p.generated = map[string]bool{}
	}
	if g, ok := p.generated[name]; ok {
		return g
	}
	g := false
	if f, _ := p.file(name); f != nil {
		g = ast.IsGenerated(f)
	}
	p.generated[name] = g
	return g
}

type nolintRange struct {
	comment  *ast.Comment
	from, to int
	col      int
	linters  []string // empty: all linters
}

func (p *Processor) suppressed(is Issue) bool {
	if is.aboutGolyze() {
		return false
	}
	rs, ok := p.ranges[is.Pos.Filename]
	if !ok {
		rs = p.buildRanges(is.Pos.Filename)
		p.ranges[is.Pos.Filename] = rs
	}
	for _, r := range rs {
		if is.Pos.Line < r.from || is.Pos.Line > r.to {
			continue
		}
		if nolintNames(r.linters, is.Linter) {
			return true
		}
	}
	return false
}

func (p *Processor) buildRanges(name string) []nolintRange {
	f, fset := p.file(name)
	if f == nil {
		return nil
	}
	return nolintRanges(f, fset, p.Aliases)
}

// NolintScope is a range of lines, as //line directives number them, that one
// comment for golangci-lint covers.
type NolintScope struct {
	Comment  *ast.Comment
	From, To int
	linters  []string // empty: all linters
}

// Covers reports whether the comment hides an issue in this range.
func (s NolintScope) Covers(is Issue) bool {
	return s.From <= is.Pos.Line && is.Pos.Line <= s.To && !is.aboutGolyze() && nolintNames(s.linters, is.Linter)
}

// NolintScopes lists what the //nolint comments of a file parsed with its
// comments cover: for each the lines of its group, and the code below it when
// that starts at the same column. Aliases are as in Processor.
func NolintScopes(f *ast.File, fset *token.FileSet, aliases map[string]string) []NolintScope {
	var out []NolintScope
	for _, r := range nolintRanges(f, fset, aliases) {
		out = append(out, NolintScope{r.comment, r.from, r.to, r.linters})
	}
	return out
}

// nolintNames reports whether a comment with these linters is for an issue of
// one.
func nolintNames(linters []string, linter string) bool {
	return len(linters) == 0 || slices.Contains(linters, linter)
}

func nolintRanges(f *ast.File, fset *token.FileSet, aliases map[string]string) []nolintRange {
	var inline []nolintRange
	for _, g := range f.Comments {
		for _, c := range g.List {
			if r, ok := parseNolint(c, g, fset, aliases); ok {
				inline = append(inline, r)
			}
		}
	}
	if len(inline) == 0 {
		return nil
	}
	// A //nolint on the line above a node, at the node's column, covers
	// the whole node.
	var expanded []nolintRange
	ast.Inspect(f, func(n ast.Node) bool {
		if n == nil {
			return true
		}
		start := fset.PositionFor(n.Pos(), true)
		for _, r := range inline {
			if r.to == start.Line-1 && start.Column == r.col {
				e := r
				if end := fset.PositionFor(n.End(), true).Line; e.to < end {
					e.to = end
				}
				expanded = append(expanded, e)
				break
			}
		}
		return true
	})
	return append(inline, expanded...)
}

func parseNolint(c *ast.Comment, g *ast.CommentGroup, fset *token.FileSet, aliases map[string]string) (nolintRange, bool) {
	names, ok := suppress.ParseNolint(c.Text)
	if !ok {
		return nolintRange{}, false
	}
	pos := fset.PositionFor(g.Pos(), true)
	r := nolintRange{comment: c, from: pos.Line, to: fset.PositionFor(g.End(), true).Line, col: pos.Column}
	for _, name := range names {
		name = strings.ToLower(name)
		if a, ok := aliases[name]; ok {
			name = a
		}
		r.linters = append(r.linters, name)
	}
	return r, true
}

// Position is a place in the JSON report.
type Position struct {
	Filename string
	Line     int
	Column   int
}

// Changes is what the JSON report says beside the issues when they are only
// those that a change added.
type Changes struct {
	Reference struct{ Commit, Name string }
	// Existing is the number of issues that were there before.
	Existing        int
	NewSuppressions []Suppression
	NotChecked      []NotChecked
	NotCompared     []NotCompared
}

// Suppression is a comment that hides issues.
type Suppression struct {
	Text string
	Pos  Position
}

// NotChecked is a file that the run did not check.
type NotChecked struct{ Filename, Reason string }

// NotCompared is a package whose issues are not told apart from the old
// ones, and are left out.
type NotCompared struct{ Dir, Reason string }

// Extra is what the JSON report says beside the issues.
type Extra struct {
	// Fixed are the issues that the run fixed, or nil when it was not asked to.
	Fixed *[]Issue
	// InBaseline is the number of issues that the baseline hides, left out when
	// it hides none.
	InBaseline int
	// Changes is nil for a run that reports every issue.
	Changes *Changes
	// NotNeeded are the rules whose premise does not hold, left out when none.
	NotNeeded []NotNeeded
	// Outcome is how the run ended.
	Outcome Outcome
	// Rel spells the files that messages name; nil leaves them. The places of
	// issues stay as they are.
	Rel func(string) string
}

// WriteJSON writes issues in the shape of golangci-lint's JSON report, so
// tools that read it read golyze's too.
func WriteJSON(w io.Writer, issues []Issue, extra Extra) error {
	type issue struct {
		FromLinter string
		Rule       string
		Level      string
		Text       string
		Hint       string `json:",omitempty"`
		Pos        Position
		End        End `json:",omitzero"`
	}
	rel := extra.Rel
	if rel == nil {
		rel = func(p string) string { return p }
	}
	list := func(issues []Issue) []issue {
		out := make([]issue, 0, len(issues))
		for _, is := range issues {
			out = append(out, issue{
				FromLinter: is.Linter, Rule: is.Rule, Level: is.Level, Text: RelativeText(is, rel), Hint: is.Hint,
				Pos: Position{is.Pos.Filename, is.Pos.Line, is.Pos.Column}, End: is.End,
			})
		}
		return out
	}
	out := struct {
		Issues     []issue
		Fixed      *[]issue `json:",omitempty"`
		InBaseline int      `json:",omitempty"`
		*Changes
		NotNeeded []NotNeeded `json:",omitempty"`
		Outcome   Outcome
	}{Issues: list(issues), InBaseline: extra.InBaseline, Changes: extra.Changes, NotNeeded: extra.NotNeeded, Outcome: extra.Outcome}
	if extra.Fixed != nil {
		l := list(*extra.Fixed)
		out.Fixed = &l
	}
	return json.NewEncoder(w).Encode(out)
}

// WriteText writes one line per issue, with its hint on lines of their own.
func WriteText(w io.Writer, issues []Issue, rel func(string) string) {
	for _, is := range issues {
		at, rule, text := is.parts(rel)
		fmt.Fprintf(w, "%s: %s: %s (%s)\n", at, is.Level, text, rule)
		if is.Hint != "" {
			fmt.Fprint(w, is.hintLines())
		}
	}
}
