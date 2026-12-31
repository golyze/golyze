package engine

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
)

// seen is what one golyze of a run could report on.
type seen struct {
	// Files tells of each linted file whether analyzers ran on all packages it
	// is in, and on what those import.
	Files map[string]bool
	// Lacking are the paths of the packages of which it is false.
	Lacking []string
	// Retired are the rules whose premise does not hold, by file.
	Retired map[string][]string
}

// lacking tells whether findings of a package can be missing because it, or one
// that it depends on, does not type-check: types and facts of a package that
// was left out are missing in those that import it. The errors of the standard
// library, and of the modules in modcache unless it is "", do not count.
func lacking(d *decided, modcache load.ModCache) func(*load.Package) bool {
	lacking := map[*load.Package]bool{}
	var lacks func(p *load.Package) bool
	lacks = func(p *load.Package) bool {
		// Nothing uses the facts of an unreferenced package.
		if !d.outcomes[p].checked() || modcache.Immutable(p) {
			return false
		}
		if known, ok := lacking[p]; ok {
			return known
		}
		lacking[p] = d.outcomes[p].Standing == incomplete || slices.ContainsFunc(d.imports(p), lacks)
		return lacking[p]
	}
	return lacks
}

// newSeen takes the linted files of a golyze, and the packages it linted.
func newSeen(s *scope, roots []*load.Package, modcache load.ModCache, d *decided) *seen {
	out := &seen{Files: lintedFiles(s, roots, d), Retired: map[string][]string{}}
	// The errors of a module in the module cache do not come and go with this
	// code.
	lacks := lacking(d, modcache)
	for _, p := range roots {
		if lacks(p) {
			out.Lacking = append(out.Lacking, p.PkgPath)
			for _, f := range analyzedFiles(p) {
				if out.Files[f] {
					out.Files[f] = false
				}
			}
		}
	}
	for p, c := range s.goMods {
		file := filepath.Join(p.Module.Dir, "go.mod")
		if c == nil || c.Ignored(file) {
			continue
		}
		// Those that are not there are ignored.
		of := slices.DeleteFunc(slices.Clone(p.Sources), func(f string) bool { _, ok := out.Files[f]; return !ok })
		if len(of) == 0 {
			continue
		}
		analyzed := !slices.ContainsFunc(of, func(f string) bool { return !out.Files[f] })
		out.Files[file] = out.Files[file] || analyzed
	}
	for p := range s.retired {
		for _, id := range s.retiredIDs(p) {
			for _, f := range append(analyzedFiles(p), filepath.Join(p.Module.Dir, "go.mod")) {
				if !slices.Contains(out.Retired[f], id) {
					out.Retired[f] = append(out.Retired[f], id)
				}
			}
		}
	}
	return out
}

// add adds what another golyze of the run saw. Each has rules that the other
// lacks, so a go.mod is analyzed only when all that lint its module could.
func (s *seen) add(other *seen) {
	for f, analyzed := range other.Files {
		before, ok := s.Files[f]
		s.Files[f] = analyzed && (before || !ok)
	}
	for f, ids := range other.Retired {
		s.Retired[f] = append(s.Retired[f], ids...)
	}
	s.Lacking = append(s.Lacking, other.Lacking...)
}

// spread marks the files of the packages that import one of Lacking. Function
// bodies are checked only where a package is linted, so an importer can miss a
// type error there: when another golyze lints it, or in another variant, as with
// its tests.
func (s *seen) spread(roots []*load.Package) {
	if len(s.Lacking) == 0 {
		return
	}
	lacking := map[*load.Package]bool{}
	var lacks func(p *load.Package) bool
	lacks = func(p *load.Package) bool {
		if known, ok := lacking[p]; ok {
			return known
		}
		lacking[p] = slices.Contains(s.Lacking, p.PkgPath) || slices.ContainsFunc(deps(p), lacks)
		return lacking[p]
	}
	for _, p := range roots {
		if !lacks(p) {
			continue
		}
		for _, f := range analyzedFiles(p) {
			if s.Files[f] {
				s.Files[f] = false
			}
		}
	}
}

// sight is what a run could report on.
type sight struct {
	files map[string]bool // see seen
	// levelIn is the level of a rule in a file, off where its premise does not hold.
	levelIn func(rule, file string) config.Level
	// silenced are the places of suppressions of a rule at off or shadow, of which
	// golyze does not say whether they are used.
	silenced map[report.Place]bool
	// configured is what the configuration of a file says of it and a rule,
	// whatever the premise of the rule.
	configured func(rule, file string) (off, ignored bool)
	// retired has the rules whose premise does not hold in a directory, also for
	// the files there that the build leaves out.
	retired map[ruleInDir]bool
}

type ruleInDir struct{ dir, rule string }

// newSight takes what the golyzes of a run saw, and the rules that the
// suppressions in the files name.
func newSight(lookup *config.Lookup, by *seen, uses []ruleUse) *sight {
	out := &sight{files: by.Files, silenced: map[report.Place]bool{}, retired: map[ruleInDir]bool{}}
	for file, ids := range by.Retired {
		for _, id := range ids {
			out.retired[ruleInDir{filepath.Dir(file), id}] = true
		}
	}
	of := func(file string) (*config.Config, error) {
		if filepath.Base(file) == "go.mod" {
			return lookup.File(lookup.GoModPath(filepath.Dir(file)))
		}
		return lookup.File(lookup.Path(filepath.Dir(file)))
	}
	out.levelIn = func(rule, file string) config.Level {
		if slices.Contains(by.Retired[file], rule) {
			return config.Off
		}
		if rule == linters.InvalidSuppression {
			return config.Error
		}
		c, err := of(file)
		if err != nil {
			return config.Off
		}
		return c.LevelFor(rule, file)
	}
	out.configured = func(rule, file string) (off, ignored bool) {
		c, err := of(file)
		if err != nil {
			return false, false
		}
		return rule != linters.InvalidSuppression && c.LevelFor(rule, file) == config.Off, c.Ignored(file)
	}
	for _, u := range uses {
		if out.levelIn(u.Rule, u.Pos.Filename) <= config.Shadow {
			out.silenced[u.Place] = true
		}
	}
	return out
}

// stillThere returns the findings with those at shadow as errors: what is only
// recorded at the moment is still in the code.
func stillThere(issues []report.Issue) []report.Issue {
	issues = slices.Clone(issues)
	for i := range issues {
		if issues[i].Level == config.Shadow.String() {
			issues[i].Level = config.Error.String()
		}
	}
	return issues
}

// StillThere counts the findings that Entries counts, and those at shadow.
func (r *Result) StillThere() map[string]baseline.Counts {
	return countEntries(stillThere(r.Issues), r.modules())
}

// StillEntryOf returns the entry that StillThere counts a finding in, for the module
// in dir.
func (r *Result) StillEntryOf(is report.Issue, dir string) (baseline.Entry, bool) {
	module, e, ok := entryOf(stillThere([]report.Issue{is})[0], r.modules())
	return e, ok && module == dir
}

// CompareWith sets OfBaseline by the records of some of the modules, as a run with
// Options.Baseline and Options.Fewer does by all. o are the options of this run, which
// needs Compare and Fresh and has to cover the entries of the records.
func (r *Result) CompareWith(records map[string]*baseline.Record, o Options) (err error) {
	b := baselines(records)
	_, _, renamed := b.hide(r.Issues, r.Issues, o.absent)
	r.OfBaseline = OfBaseline{Renamed: b.at(renamed, r.Issues), Fewer: b.fewer(r.Issues, func() *sight { return r.sight }, o.absent)}
	r.OfBaseline.Beside, err = r.buildsBeside(o)
	return err
}

// Missing tells of the entries of the module in dir, one of ModuleDirs, whether the
// run could have left out findings of them that are in the code. The run needs
// Options.Fresh.
func (r *Result) Missing(dir string) func(baseline.Entry) bool { return r.sight.missing(dir) }

func (s *sight) missing(dir string) func(baseline.Entry) bool {
	sources := map[string]*baseline.Source{}
	return func(e baseline.Entry) bool {
		if sources[e.Dir] == nil {
			sources[e.Dir] = baseline.ReadSource(dir, e.Dir)
		}
		return s.misses(e, sources[e.Dir])
	}
}

// Reach says whether golyze run can report what an entry counts.
type Reach int

const (
	// Reachable: it can, or golyze cannot tell that it cannot.
	Reachable Reach = iota
	// RuleOff: the rule is off in every file that holds the declaration.
	RuleOff
	// InIgnored: `ignores` leaves out such a file where the rule is not off, and
	// no other such file is reachable.
	InIgnored
	// OffBroken: the rule is off in every file of the directory, one of which
	// does not parse and can have more declarations.
	OffBroken
	// NoPremise: the premise of the rule does not hold for such a file, in which
	// the rule is not off, and no other such file is reachable.
	NoPremise
)

// Reach tells it of the entries of the module in dir, one of ModuleDirs, that
// the run found nothing of. The run needs Options.Fresh.
func (r *Result) Reach(dir string) func(baseline.Entry) Reach {
	sources := map[string]*baseline.Source{}
	return func(e baseline.Entry) Reach {
		if sources[e.Dir] == nil {
			sources[e.Dir] = baseline.ReadSource(dir, e.Dir)
		}
		return r.sight.reach(e, sources[e.Dir])
	}
}

// reach goes by the configuration of each file alone, since that says the same
// of every build and of generated code, and by the premise of the rule. A rule at
// shadow is not off here, and a package with a file that
// does not parse can have the declaration anywhere.
func (s *sight) reach(e baseline.Entry, src *baseline.Source) Reach {
	of := func(file string) Reach {
		switch off, ignored := s.configured(e.Rule, file); {
		case off:
			return RuleOff
		case s.retired[ruleInDir{filepath.Dir(file), e.Rule}]:
			return NoPremise
		case ignored:
			return InIgnored
		}
		return Reachable
	}
	// No Go file has what an entry about go.mod or assembly counts.
	if name, ok := strings.CutPrefix(e.Decl, baseline.FileMark); ok && (name == "go.mod" || report.IsAssembly(name)) {
		// Removing a line of `ignores` brings back nothing of a file that is gone.
		if at := of(filepath.Join(src.Dir, name)); at != InIgnored && at != NoPremise || src.Has(e) {
			return at
		}
		return Reachable
	}
	offInAll := !slices.ContainsFunc(src.Files, func(f baseline.SourceFile) bool {
		off, _ := s.configured(e.Rule, f.Path)
		return !off
	})
	if slices.ContainsFunc(src.Files, func(f baseline.SourceFile) bool { return f.Broken }) {
		if offInAll {
			return OffBroken
		}
		return Reachable
	}
	out, held := RuleOff, false
	for _, f := range src.Files {
		if !f.Has(e) {
			continue
		}
		switch of(f.Path) {
		case Reachable:
			return Reachable
		case InIgnored:
			out = InIgnored
		case NoPremise:
			if out == RuleOff {
				out = NoPremise
			}
		}
		held = true
	}
	if held {
		return out
	}
	// The declaration is gone: only a directory with the rule off in all of it
	// says so, and one with no file left only for a file that would be in it.
	if len(src.Files) == 0 {
		offInAll, _ = s.configured(e.Rule, filepath.Join(src.Dir, "_.go"))
	}
	if offInAll {
		return RuleOff
	}
	return Reachable
}

// misses reports whether the run could have left out findings of an entry that
// are in the code: where the rule is off or its premise does not hold, where
// the package or one that it imports does not type-check, and in files that the
// build, `ignores` or golyze leaves out.
func (s *sight) misses(e baseline.Entry, src *baseline.Source) bool {
	// No Go file has what an entry about go.mod or assembly counts.
	if name, ok := strings.CutPrefix(e.Decl, baseline.FileMark); ok && (name == "go.mod" || report.IsAssembly(name)) {
		file := filepath.Join(src.Dir, name)
		return src.Has(e) && (!s.files[file] || s.levelIn(e.Rule, file) == config.Off)
	}
	if e.Rule == linters.UnusedSuppression && s.silenced[report.Place{Dir: src.Dir, Decl: e.Decl, ExternalTest: e.Test}] {
		return true
	}
	return s.unread(e, src, func(file string) bool {
		return s.levelIn(e.Rule, file) == config.Off
	})
}

// unread reports whether the run could have left out what an entry counts in a
// file that has its declaration: where the package or one that it imports does
// not type-check, in files that the build, `ignores` or golyze leaves out, and
// in those that off returns true for.
func (s *sight) unread(e baseline.Entry, src *baseline.Source, off func(file string) bool) bool {
	for _, f := range src.Files {
		analyzed, linted := s.files[f.Path]
		switch {
		case linted && !analyzed && f.Decls.Test == e.Test:
			return true // whatever it declares: its package has a type error
		case !f.Has(e) && (linted || !f.CanHave(e)):
			// It is not the file of the entry, or declares something else.
		case !linted, f.Generated, off(f.Path):
			return true
		}
	}
	return false
}
