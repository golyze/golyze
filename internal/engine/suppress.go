package engine

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/suppress"
)

// The rule IDs of errors in the linted code. They are no checks, so
// .golyze.yaml cannot set them and no comment suppresses them.
const (
	syntaxRule    = "golyze/syntax"
	typecheckRule = "golyze/typecheck"
)

// suppressions holds the //golyze:ignore comments that the findings of one
// linted package can fall under.
type suppressions struct {
	*scope
	*placer
	config *config.Config             // of the package
	files  map[string]*suppressedFile // by path as in Package.Sources
	// elsewhere: a comment in a file of another package covered a finding of
	// this one.
	elsewhere bool
}

type suppressedFile struct {
	comments  []*comment
	foreign   []foreignComment
	generated bool
	own       bool // a file of the package
}

type comment struct {
	*suppress.Comment
	used []bool // by index in Rules
}

// ruleUse is one rule ID of a valid comment, as a package that holds the
// file, or reports into it, found it.
type ruleUse struct {
	Pos  token.Position
	Rule string
	// Unused: golyze/unused-suppression is on, the rule is needed for the
	// package, and the comment covered no finding of it. What the levels say
	// of it is for unusedSuppressions, as a cache entry holds at others.
	Unused bool
	// Used: the comment covered a finding of the rule, at any level.
	Used  bool
	Place report.Place
	Of    report.TextID // the text that Pos is a place in
}

// readSuppressions reads the comments of a package's files.
func (sc *scope) readSuppressions(o Options, u *check.Unit, fset *token.FileSet) *suppressions {
	s := &suppressions{scope: sc, placer: newPlacer(u, fset, o.read), config: sc.files[u.Pkg], files: map[string]*suppressedFile{}}
	for _, f := range u.Files {
		name := s.written(f.Package).Filename
		if !slices.Contains(u.Pkg.Sources, name) {
			continue // written by cgo
		}
		comments := suppress.Parse(fset, f)
		if fset.PositionFor(f.Package, false).Filename != name {
			// cgo's output has other lines than the file it was made from, and
			// counts as generated.
			s.files[name] = &suppressedFile{}
			if len(comments) > 0 || len(suppress.ForeignComments(f)) > 0 {
				s.files[name] = s.parse(name)
			}
			s.files[name].own = true
			continue
		}
		file := &suppressedFile{comments: s.check(comments), foreign: s.foreignComments(name, fset, f), own: true}
		file.generated = len(comments) > 0 && ast.IsGenerated(f)
		s.files[name] = file
	}
	return s
}

// parse reads the comments of a file that the package does not hold parsed
// as it is written.
func (s *suppressions) parse(name string) *suppressedFile {
	src, err := s.read(name)
	if err != nil {
		return &suppressedFile{}
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return &suppressedFile{}
	}
	return &suppressedFile{comments: s.check(suppress.Parse(fset, f)), foreign: s.foreignComments(name, fset, f), generated: ast.IsGenerated(f)}
}

// check adds what is wrong with the rule IDs to the comments' problems.
func (s *suppressions) check(comments []*suppress.Comment) []*comment {
	out := make([]*comment, 0, len(comments))
	for _, c := range comments {
		left := slices.DeleteFunc(slices.Clone(c.Rules), func(r suppress.Rule) bool { now, old := s.config.OldIDs[r.ID]; return old && now == "" })
		if len(left) > 0 { // or it stays the mistake that it is
			c.Rules = left
		}
		for i, r := range c.Rules {
			if now := s.config.OldIDs[r.ID]; now != "" {
				r.ID, c.Rules[i].ID = now, now
			}
			// A nil check may be a Go rule this golyze was not built with.
			chk, err := s.find(s.config, r.ID)
			switch {
			case r.ID == linters.ForeignSuppression:
			case r.ID == syntaxRule || r.ID == typecheckRule || chk != nil && report.AboutGolyze(chk.Linter.Name, chk.ID()):
				c.Problems = append(c.Problems, r.ID+" cannot be suppressed")
			case err != nil:
				c.Problems = append(c.Problems, err.Error())
			}
		}
		out = append(out, &comment{Comment: c, used: make([]bool, len(c.Rules))})
	}
	return out
}

// covers reports whether a comment covers a finding, and records its rule ID
// as used in every comment that does.
func (s *suppressions) covers(is report.Issue) bool {
	name := is.Source.Filename
	if name == "" {
		return false
	}
	f := s.files[name]
	if f == nil {
		f = s.parse(name)
		s.files[name] = f
	}
	covered := false
	for _, c := range f.comments {
		if len(c.Problems) > 0 || !c.Covers(is.Source.Line) {
			continue
		}
		for i, r := range c.Rules {
			if r.ID == is.Rule {
				c.used[i], covered = true, true
			}
		}
	}
	s.elsewhere = s.elsewhere || covered && !f.own
	return covered
}

// findings are the mistakes in the package's comments and the missing
// reasons. The tree of a package with syntax errors is incomplete, so its
// comments wait until those are fixed.
func (s *suppressions) findings() []report.Issue {
	if len(s.unit.ParseErrors) > 0 {
		return nil
	}
	var out []report.Issue
	for name, f := range s.files {
		if len(f.comments) == 0 {
			continue
		}
		entry, _ := s.config.RuleFor(linters.SuppressionReason, name)
		reason := entry.Level
		// Checks has read the same option without an error.
		pattern, _ := linters.ReasonPattern(entry.Options)
		for _, c := range f.comments {
			for _, p := range c.Problems {
				out = append(out, ownIssue(linters.InvalidSuppression, config.Error, c.Pos, p+"; this comment suppresses nothing"))
			}
			if len(c.Problems) > 0 || reason == config.Off {
				continue
			}
			if c.Reason == "" {
				out = append(out, ownIssue(linters.SuppressionReason, reason, c.Pos, "this comment gives no reason; write why after the rule IDs"))
			} else if pattern != nil && !pattern.MatchString(c.Reason) {
				out = append(out, ownIssue(linters.SuppressionReason, reason, c.Pos, fmt.Sprintf("the reason %q does not match the pattern %q", c.Reason, pattern)))
			}
		}
	}
	return out
}

// goModComments returns a finding for each comment in the go.mod files of the
// modules that roots, those linted as a whole, are in.
func goModComments(s *scope, roots []*load.Package, read func(string) ([]byte, error)) []report.Issue {
	var out []report.Issue
	seen := map[string]bool{}
	for _, p := range roots {
		c := s.goMods[p]
		if c == nil || seen[p.Module.Dir] {
			continue
		}
		seen[p.Module.Dir] = true
		name := filepath.Join(p.Module.Dir, "go.mod")
		data, err := read(name)
		if err != nil || c.Ignored(name) {
			continue
		}
		for _, comment := range suppress.InGoMod(name, data) {
			for _, problem := range comment.Problems {
				is := ownIssue(linters.InvalidSuppression, config.Error, comment.Pos, problem+"; this comment suppresses nothing")
				is.Place = report.Place{Dir: p.Module.Dir, Decl: baseline.FileMark + "go.mod"}
				out = append(out, is)
			}
		}
	}
	return out
}

func ownIssue(rule string, level config.Level, pos token.Position, text string) report.Issue {
	return report.Issue{Rule: rule, Linter: report.OwnLinter, Level: level.String(), Text: text, Pos: pos}
}

// uses lists the rule IDs of the valid comments, after the package's findings
// went through covers. A file that golyze reports nothing of has only those that
// hid a finding all the same, which a //line directive put into another file.
func (s *suppressions) uses(decls *declFinder) []ruleUse {
	u := s.unit
	skipped := u.Untyped()
	broken := map[string]bool{}
	for _, err := range u.ParseErrors {
		broken[errPos(err).Filename] = true // its tree lacks code, and so declarations
	}
	var out []ruleUse
	for name, f := range s.files {
		if len(f.comments) == 0 || broken[name] {
			continue
		}
		listed := f.own && !f.generated && !s.config.Ignored(name)
		judged := listed && !skipped && s.config.LevelFor(linters.UnusedSuppression, name) != config.Off
		for _, c := range f.comments {
			if len(c.Problems) > 0 {
				continue
			}
			for i, r := range c.Rules {
				chk, _ := s.find(s.config, r.ID)
				unused := judged && !c.used[i] && !s.retired[u.Pkg][chk] && (chk == nil || s.wants(chk))
				if listed || c.used[i] {
					use := ruleUse{Pos: r.Pos, Rule: r.ID, Unused: unused, Used: c.used[i], Of: u.Texts[name]}
					use.Place = decls.at(r.Pos)
					out = append(out, use)
				}
			}
		}
	}
	return out
}

// unusedSuppressions reports the rule IDs that every package of the run
// that holds their file found unused. read returns the text of a file, for the
// fixes; without it they have none.
func unusedSuppressions(l *config.Lookup, uses []ruleUse, read func(string) ([]byte, error)) []report.Issue {
	needed := map[token.Position]bool{}
	for _, u := range uses {
		if !u.Unused {
			needed[u.Pos] = true
		}
	}
	var out []report.Issue
	reported := map[token.Position]bool{}
	removals := removals{read: read, files: map[string]removable{}}
	for _, u := range uses {
		if !needed[u.Pos] && !reported[u.Pos] { // variants of a package share files
			reported[u.Pos] = true
			// A package of the run holds the file, so its configuration was
			// read without an error.
			c, _ := l.In(filepath.Dir(u.Pos.Filename))
			if c.LevelFor(u.Rule, u.Pos.Filename) <= config.Shadow {
				continue
			}
			is := ownIssue(linters.UnusedSuppression, c.LevelFor(linters.UnusedSuppression, u.Pos.Filename), u.Pos, u.Rule+" suppresses nothing here; remove it")
			is.Place = u.Place
			if read != nil {
				is.SetFix(removals.of(c, u))
			}
			out = append(out, is)
		}
	}
	return out
}

// Suppression is one rule ID of a //golyze:ignore or //golyze:ignore-file
// comment without a mistake.
type Suppression struct {
	Pos  token.Position // of the rule ID
	Rule string
	// Place is that of a finding there.
	Place report.Place
	// Covers: it hides a finding of the rule.
	Covers bool
}

// suppressionsOf lists the suppressions of the files that a run found, sorted.
func suppressionsOf(uses []ruleUse) []Suppression {
	var out []Suppression
	seen := map[token.Position]int{}
	for _, u := range uses {
		if i, ok := seen[u.Pos]; ok { // variants of a package share files
			out[i].Covers = out[i].Covers || u.Used
			continue
		}
		seen[u.Pos] = len(out)
		out = append(out, Suppression{Pos: u.Pos, Rule: u.Rule, Place: u.Place, Covers: u.Used})
	}
	slices.SortFunc(out, func(a, b Suppression) int {
		return cmp.Or(cmp.Compare(a.Pos.Filename, b.Pos.Filename), a.Pos.Line-b.Pos.Line, a.Pos.Column-b.Pos.Column)
	})
	return out
}

// ModuleOf returns the directory of the main module that a suppression is in, or "".
func (r *Result) ModuleOf(s Suppression) string {
	module, _, _ := entryIn(report.Issue{Rule: s.Rule, Place: s.Place}, r.modules())
	return module
}
