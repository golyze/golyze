// Package report turns analyzer diagnostics into the issues golyze prints:
// it drops what the configuration excludes, applies suppressions, and
// formats the rest.
package report

import (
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
	// Order decides which issue survives when only one per line is kept.
	Order [3]int
	// Source is where the finding stands in its file as written, when a //line
	// directive puts Pos on another line. Filter clears it otherwise, to keep
	// it out of the cache.
	Source token.Position
	// Place is what the baseline knows the finding by.
	Place Place
	// ExpectNoLint marks a nolintlint candidate for an unused //nolint
	// directive, kept only if no issue fell under the directive:
	// ExpectedLinter is the linter it names, or empty for a bare one.
	ExpectNoLint   bool
	ExpectedLinter string
	// About is the full name of the function an errcheck issue is about, whose
	// message gives the call as the source writes it.
	About string

	fix *Fix // see SetFix
}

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

// NolintLinter is the linter whose issues a bare //nolint does not cover.
const NolintLinter = "nolintlint"

// OwnLinter is the linter of the rules about golyze's suppression comments.
// No comment suppresses their issues, and all of them are shown, however many
// share a line.
const OwnLinter = "golyze"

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
	// Nolint honors golangci-lint's //nolint comments. Without it, nolintlint's
	// candidates for unused ones are dropped, as nothing shows which are used.
	Nolint bool
	// UniqByLine keeps one issue per line, as golangci-lint does by default.
	UniqByLine bool
	// Files gives already-parsed files by name, to avoid parsing again.
	Files map[string]*ast.File
	Fset  *token.FileSet
	// ReadFile reads the others; nil reads them from the disk.
	ReadFile func(string) ([]byte, error)
	// Aliases maps a //nolint linter name to the linter it means.
	Aliases map[string]string
	// Enabled says whether a linter runs; a //nolint naming a linter that
	// does not is not reported as unused. Nil means every linter runs.
	Enabled func(linter string) bool
	// Ignore says whether a //golyze:ignore comment covers an issue. It is
	// asked about every issue such a comment could hide, also when a
	// //nolint covers it, so it learns which comments are used.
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

// Filter drops issues outside Go files and go.mod, in generated files, and under
// suppression comments. It works per issue, so the issues of one package can be
// filtered alone and kept.
func (p *Processor) Filter(issues []Issue) []Issue {
	if p.generated == nil {
		p.generated = map[string]bool{}
		p.ranges = map[string][]nolintRange{}
	}
	out := issues[:0]
	var candidates []Issue
	for _, is := range issues {
		// go.mod is the one file besides Go sources whose issues golangci-lint keeps.
		if is.Pos.Filename == "" || !strings.HasSuffix(is.Pos.Filename, ".go") && filepath.Base(is.Pos.Filename) != "go.mod" {
			continue
		}
		if p.Generated != GeneratedOff && p.isGenerated(is.Pos.Filename) {
			continue
		}
		if is.ExpectNoLint {
			if p.Nolint {
				candidates = append(candidates, is)
			}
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
	// Whether a directive is unused depends on the other issues, so the
	// candidates wait until all of them have been matched against it.
	for _, is := range candidates {
		if !p.unusedDirective(is) || p.ignored(is) {
			continue
		}
		is.ExpectNoLint = false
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
	return p.Ignore != nil && is.Linter != OwnLinter && p.Ignore(is)
}

// Finish keeps one issue per line when UniqByLine, across all packages, and
// sorts. Issues to hide must be gone before, or they hide others on their
// lines.
func (p *Processor) Finish(issues []Issue) []Issue {
	var own, out []Issue
	seen := map[Issue]bool{}
	for _, is := range issues {
		if is.Linter != OwnLinter {
			out = append(out, is)
		} else if !seen[is] { // variants of a package share files
			seen[is] = true
			own = append(own, is)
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
			if j, ok := best[k]; !ok || less(is.Order, out[j].Order) {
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
	out = append(out, own...)
	Sort(out)
	return out
}

// Distinct sorts issues and drops repeated ones, which the variants of a
// package report about the files they share.
func Distinct(issues []Issue) []Issue {
	seen := map[Issue]bool{}
	out := make([]Issue, 0, len(issues))
	for _, is := range issues {
		k := is
		// The order counts the diagnostics of one variant.
		k.Order, k.Pos.Offset, k.fix = [3]int{}, 0, nil
		if !seen[k] {
			seen[k] = true
			out = append(out, is)
		}
	}
	Sort(out)
	return out
}

func less(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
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

func (p *Processor) isGenerated(name string) bool {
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
	// matched holds the linters whose issues the directive suppressed; ranges
	// expanded from one directive share it.
	matched map[string]bool
}

func (p *Processor) suppressed(is Issue) bool {
	if is.Linter == OwnLinter {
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
			r.matched[is.Linter] = true
			return true
		}
	}
	return false
}

// unusedDirective reports whether a candidate stands: no range around it
// is a directive for nolintlint, or has suppressed an issue of the linter
// the candidate expects, and that linter runs.
func (p *Processor) unusedDirective(is Issue) bool {
	if is.ExpectedLinter != "" && p.Enabled != nil && !p.Enabled(is.ExpectedLinter) {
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
		if slices.Contains(r.linters, NolintLinter) {
			return false
		}
		if is.ExpectedLinter != "" && r.matched[is.ExpectedLinter] || is.ExpectedLinter == "" && len(r.matched) > 0 {
			return false
		}
	}
	return true
}

func (p *Processor) buildRanges(name string) []nolintRange {
	f, fset := p.file(name)
	if f == nil {
		return nil
	}
	return nolintRanges(f, fset, p.Aliases)
}

// NolintScope is a range of lines, as //line directives number them, that a
// //nolint comment covers.
type NolintScope struct {
	Comment  *ast.Comment
	From, To int
	linters  []string // empty: all linters
}

// Covers reports whether the comment hides an issue in this range.
func (s NolintScope) Covers(is Issue) bool {
	return s.From <= is.Pos.Line && is.Pos.Line <= s.To && is.Linter != OwnLinter && nolintNames(s.linters, is.Linter)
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
// one. A bare comment does not cover nolintlint, so that it can report the
// comment itself.
func nolintNames(linters []string, linter string) bool {
	return len(linters) == 0 && linter != NolintLinter || slices.Contains(linters, linter)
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
		start := fset.Position(n.Pos())
		for _, r := range inline {
			if r.to == start.Line-1 && start.Column == r.col {
				e := r
				if end := fset.Position(n.End()).Line; e.to < end {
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
	pos := fset.Position(g.Pos())
	r := nolintRange{comment: c, from: pos.Line, to: fset.Position(g.End()).Line, col: pos.Column, matched: map[string]bool{}}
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

// WriteJSON writes issues in the shape of golangci-lint's JSON report, so
// tools that read it read golyze's too. changes is nil for a run that
// reports every issue. inBaseline is the number of issues that the baseline hides,
// and is left out when it hides none.
func WriteJSON(w io.Writer, issues []Issue, changes *Changes, inBaseline int, notNeeded ...NotNeeded) error {
	type issue struct {
		FromLinter string
		Rule       string
		Level      string
		Text       string
		Hint       string `json:",omitempty"`
		Pos        Position
	}
	out := struct {
		Issues     []issue
		InBaseline int `json:",omitempty"`
		*Changes
		NotNeeded []NotNeeded `json:",omitempty"`
	}{Issues: make([]issue, 0, len(issues)), InBaseline: inBaseline, Changes: changes, NotNeeded: notNeeded}
	for _, is := range issues {
		out.Issues = append(out.Issues, issue{
			FromLinter: is.Linter, Rule: is.Rule, Level: is.Level, Text: is.Text, Hint: is.Hint,
			Pos: Position{is.Pos.Filename, is.Pos.Line, is.Pos.Column},
		})
	}
	enc := json.NewEncoder(w)
	return enc.Encode(out)
}

// WriteText writes one line per issue.
func WriteText(w io.Writer, issues []Issue, rel func(string) string) {
	for _, is := range issues {
		fmt.Fprintf(w, "%s:%d:%d: %s (%s)\n", rel(is.Pos.Filename), is.Pos.Line, is.Pos.Column, is.Text, is.Rule)
		if is.Hint != "" {
			fmt.Fprintf(w, "\thint: %s\n", is.Hint)
		}
	}
}

// WriteAgent writes the compact format for coding agents: one line per
// issue, capped, with the hint inline.
func WriteAgent(w io.Writer, issues []Issue, rel func(string) string, limit int) {
	for i, is := range issues {
		if limit > 0 && i == limit {
			fmt.Fprintf(w, "... %d more; narrow the run to fewer files or packages, or pass --max-diagnostics 0\n", len(issues)-limit)
			return
		}
		line := fmt.Sprintf("%s:%d:%d: %s: %s", rel(is.Pos.Filename), is.Pos.Line, is.Pos.Column, is.Rule, is.Text)
		if is.Hint != "" {
			line += " (hint: " + is.Hint + ")"
		}
		fmt.Fprintln(w, line)
	}
}
