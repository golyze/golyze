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

	"github.com/golyze/golyze/internal/escape"
)

// Issue is one diagnostic as printed.
type Issue struct {
	Rule   string
	Linter string
	Level  string
	Text   string
	Pos    token.Position
	// End is the first byte after the finding, in the file of Pos. It is zero
	// when the rule gives none.
	End End
	// Source is where the finding stands in its file as written, when a //line
	// directive puts Pos on another line. Filter clears it otherwise, to keep
	// it out of the cache.
	Source token.Position
	// Place is what the baseline knows the finding by.
	Place Place
	// CgoFailed: the package was not analyzed because cgo failed on it or on one
	// that it needs. No comparison with older code may leave the issue out.
	CgoFailed bool
	// Undownloaded is set on a type error at an import for which go needs a module that it
	// could not download: that module, as path@version, or the directory that should hold it
	// by a replace directive. No comparison with older code may
	// leave the issue out either.
	Undownloaded string `json:",omitempty"`
	// WholeFile: the finding is about a comment of another tool that covers its
	// whole file, so it covers other code in another one.
	WholeFile bool
	// ReportedIn is set on an issue at an import that is about an error that
	// targets report: their directories, each followed by a NUL. A run that
	// reports one of them leaves the issue out. It is there for a comparison,
	// whose targets are wider than what it reports.
	ReportedIn string `json:",omitempty"`
	// Related: it only adds to a finding on the same line, whose rule, a Go rule,
	// names it as related information. The baseline counts it, and Finish leaves it out.
	Related bool
	// Suppressed: a //golyze:ignore comment covers it. Only a comparison has such an
	// issue, to know what became of an old one: nothing counts or shows it.
	Suppressed bool `json:",omitempty"`
	// Note has the lines that the text format prints below the finding: the
	// related information of a built-in rule, and what the run has to say about it.
	Note string
	// Undefined is set on a type error about a name that does not exist: the
	// directory and the name of the package that lacks it, the type whose method
	// it would be or "", and the name, separated by NULs.
	Undefined string `json:",omitempty"`

	fix *Fix // see SetFix
}

// AddNote adds lines to the note.
func (is *Issue) AddNote(lines string) {
	if is.Note != "" {
		is.Note += "\n"
	}
	is.Note += lines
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
var codeRules = map[string]bool{"golyze/nil-wrap": true, "golyze/lost-write": true, "golyze/late-header": true, "golyze/new-pointer-comparison": true, "golyze/scanner-err-in-loop": true, "golyze/local-time-as-utc": true, "golyze/json-trailing-input": true}

// AboutGolyze reports whether a rule is about golyze's comments or
// configuration.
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
	// Files gives already-parsed files by name, to avoid parsing again.
	Files map[string]*ast.File
	Fset  *token.FileSet
	// ReadFile reads the others; nil reads them from the disk.
	ReadFile func(string) ([]byte, error)
	// Ignore says whether a //golyze:ignore comment covers an issue. It is
	// asked about every issue such a comment could hide, so it learns which
	// comments are used.
	Ignore func(Issue) bool
	// Place finds the Place of a position in a file as written; nil finds none.
	Place func(token.Position) Place

	generated map[string]bool
}

// Process filters and sorts issues.
func (p *Processor) Process(issues []Issue) []Issue {
	shown, _ := p.Filter(issues)
	return Finish(shown)
}

// ShowsIn reports whether golyze shows issues in a file: a Go file, an
// assembly file, or go.mod.
func ShowsIn(filename string) bool {
	return strings.HasSuffix(filename, ".go") || IsAssembly(filename) || filepath.Base(filename) == "go.mod"
}

// CanIgnore reports whether a //golyze:ignore in a file can suppress an issue there, of
// the files that ShowsIn has.
func CanIgnore(filename string) bool { return strings.HasSuffix(filename, ".go") }

// IsAssembly reports whether a file is Go assembly, where asmdecl and
// framepointer report. The .S and .sx files of a cgo package are C's.
func IsAssembly(filename string) bool { return strings.HasSuffix(filename, ".s") }

// Filter drops issues in other files than ShowsIn names, in generated Go files,
// and under suppression comments. Assembly never counts as generated: the rules
// that report there look for mistakes, and go vet shows them in all of it. It works per issue, so the issues of one package can be
// filtered alone and kept. Those under a comment it returns apart, without their fixes.
func (p *Processor) Filter(issues []Issue) (shown, suppressed []Issue) {
	shown = issues[:0]
	for _, is := range issues {
		if !ShowsIn(is.Pos.Filename) {
			continue
		}
		if p.Generated != GeneratedOff && p.IsGenerated(is.Pos.Filename) {
			continue
		}
		if p.ignored(is) {
			is.Suppressed, is.fix = true, nil
			suppressed = append(suppressed, p.keep(is))
			continue
		}
		shown = append(shown, p.keep(is))
	}
	return shown, suppressed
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

// Finish returns the issues of all packages that a run shows, sorted: each one
// once, and no related information on the line of its finding.
func Finish(issues []Issue) []Issue {
	type printed struct {
		file         string
		line, column int
		rule, text   string
	}
	seen := map[printed]bool{}
	out := make([]Issue, 0, len(issues))
	for _, is := range issues {
		k := printed{is.Pos.Filename, is.Pos.Line, is.Pos.Column, is.Rule, is.Text}
		if is.Related || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, is)
	}
	Sort(out)
	return out
}

// OnlyRules returns the issues of the named rules, or all of them when none is
// named. Syntax and type errors stay, since no rule can run on such a package.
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
		k.Pos.Offset, k.End, k.fix = 0, End{}, nil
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
	// Assembly is checked whatever its header says, so it is not read for one.
	if !IsAssembly(name) {
		if f, _ := p.file(name); f != nil {
			g = ast.IsGenerated(f)
		}
	}
	p.generated[name] = g
	return g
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
	Existing int
	// Unedited has those of the issues that are in code that the change did not edit,
	// by the command that records them, left out when there is none.
	Unedited []Unedited `json:",omitempty"`
	// Weaker is what makes golyze check less, left out when nothing does.
	Weaker []Weaker `json:",omitempty"`
	// Recorded are the rules of which the baseline has more than before.
	Recorded []RuleCount `json:",omitempty"`
	// Behind is there when commits of the revision that the change does not have decide
	// what is listed.
	Behind *Behind `json:",omitempty"`
	// RaisedGo has the old issues that only a raised `go` line shows.
	RaisedGo []RaisedGo `json:",omitempty"`
	// IntoBuild has the old issues that only show since the change brought files into the
	// build, by module.
	IntoBuild []IntoBuild `json:",omitempty"`
	// Unrecorded has the other old issues that golyze run reports only since the change,
	// by module and by what the change did.
	Unrecorded []Unrecorded `json:",omitempty"`
	// BroughtBack has the old issues that are not new since the change brings back their
	// code together with their entries in the baseline.
	BroughtBack     []BroughtBack `json:",omitempty"`
	NewSuppressions []Suppression
	NotChecked      []NotChecked
	NotCompared     []NotCompared
}

// Behind is a change that does not have some commits of the revision that it is compared
// with. What only those did is not in Weaker, Recorded, BroughtBack and NewSuppressions.
type Behind struct {
	Commits   int
	MergeBase string
	// Findings are the new issues in code that only those commits changed.
	Findings []Position `json:",omitempty"`
}

// Unedited are the places of new issues in code that the change did not edit, and the
// command that records them as existing, if one compares with the same commit.
type Unedited struct {
	Command  string `json:",omitempty"`
	Findings []Position
}

// BroughtBack are the places of issues whose code and entries in the baseline Commit had,
// the last one before Until changed either.
type BroughtBack struct {
	Commit, Until string
	Findings      []Position
}

// RuleCount is a number of findings of a rule.
type RuleCount struct {
	Rule  string
	Count int
}

// RaisedGo is a `go` line that a change raised, and the findings that only it shows
// in code from before the change, by rule.
type RaisedGo struct {
	Pos   Position
	Text  string
	Rules []RuleCount
}

// IntoBuild are the files of a module that a change brought into the build, and the
// findings in code from before the change that only show since then, by rule.
type IntoBuild struct {
	Files []string
	Text  string
	Rules []RuleCount
}

// Unrecorded are findings in code from before a change that golyze run reports since the
// change, by rule, with what the change did and the command that records them.
type Unrecorded struct {
	Text  string
	Rules []RuleCount
}

// Weaker is a change of the configuration, or of a rule, that makes golyze check
// less.
type Weaker struct {
	Pos  Position
	Rule string `json:",omitempty"` // when it is about one
	Text string
}

// Suppression is a comment that hides issues, or can.
type Suppression struct {
	Text string
	// Of are the analyzers that read the comment by themselves, unless it is golyze's.
	Of  []string `json:",omitempty"`
	Pos Position
}

// NotChecked is a file that the run did not check.
type NotChecked struct{ Filename, Reason string }

// NotCompared is a package whose issues are not told apart from the old
// ones, and are left out. With a Filename it is only that file of the package.
type NotCompared struct {
	Dir      string
	Filename string `json:",omitempty"`
	Reason   string
}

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
		Note       string `json:",omitempty"`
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
				FromLinter: is.Linter, Rule: is.Rule, Level: is.Level, Text: RelativeText(is, rel), Note: is.Note,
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

// WriteText writes one line per issue, with its note on lines of their own.
func WriteText(w io.Writer, issues []Issue, rel func(string) string) {
	for _, is := range issues {
		at, rule, text := is.parts(rel)
		fmt.Fprintf(w, "%s: %s: %s (%s)\n", at, is.Level, text, rule)
		if is.Note != "" {
			fmt.Fprintf(w, "\t%s\n", strings.Join(escape.Lines(is.Note), "\n\t"))
		}
	}
}
