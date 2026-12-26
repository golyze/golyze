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
func lacking(state map[*load.Package]*pkgState, modcache string) func(*load.Package) bool {
	lacking := map[*load.Package]bool{}
	var lacks func(p *load.Package) bool
	lacks = func(p *load.Package) bool {
		st := state[p]
		// Nothing uses the facts of a skipped package, which was not checked.
		if st == nil || st.skipped || immutable(p, modcache) {
			return false
		}
		if known, ok := lacking[p]; ok {
			return known
		}
		lacking[p] = st.untyped || slices.ContainsFunc(st.depList(p), lacks)
		return lacking[p]
	}
	return lacks
}

// newSeen takes the linted files of a golyze, and its packages.
func newSeen(s *scope, g *load.Graph, state map[*load.Package]*pkgState) *seen {
	out := &seen{Files: lintedFiles(s, g, state), Retired: map[string][]string{}}
	// The errors of a module in the module cache do not come and go with this
	// code.
	lacks := lacking(state, g.GoEnv["GOMODCACHE"])
	for _, p := range g.Roots {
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
}

// newSight takes what the golyzes of a run saw, and the rules that the
// suppressions in the files name.
func newSight(lookup *config.Lookup, by *seen, uses []ruleUse) *sight {
	out := &sight{files: by.Files, silenced: map[report.Place]bool{}}
	out.levelIn = func(rule, file string) config.Level {
		if slices.Contains(by.Retired[file], rule) {
			return config.Off
		}
		if rule == linters.InvalidSuppression {
			return config.Error
		}
		path := lookup.Path(filepath.Dir(file))
		if filepath.Base(file) == "go.mod" {
			path = lookup.GoModPath(filepath.Dir(file))
		}
		c, err := lookup.File(path)
		if err != nil {
			return config.Off
		}
		return c.LevelFor(rule, file)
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

// Missing tells of the entries of the module in dir, one of ModuleDirs, whether the
// run could have left out findings of them that are in the code. The run needs
// Options.Fresh.
func (r *Result) Missing(dir string) func(baseline.Entry) bool { return r.sight.missing(dir) }

func (s *sight) missing(dir string) func(baseline.Entry) bool {
	sources := map[string]*baseline.Source{}
	return func(e baseline.Entry) bool {
		if sources[e.Dir] == nil {
			sources[e.Dir] = baseline.ReadSource(filepath.Join(dir, filepath.FromSlash(e.Dir)))
		}
		return s.misses(e, sources[e.Dir])
	}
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
		case !f.Has(e) && (linted || !f.Broken):
			// It declares something else.
		case !linted, f.Generated, off(f.Path):
			return true
		}
	}
	return false
}
