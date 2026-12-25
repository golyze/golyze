package engine

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/rename"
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
func newSeen(s *scope, linted []File, g *load.Graph, state map[*load.Package]*pkgState) *seen {
	out := &seen{Files: map[string]bool{}, Retired: map[string][]string{}}
	for _, f := range linted {
		out.Files[f.Path] = f.Analyzed
	}
	// The errors of a module in the module cache do not come and go with this
	// code.
	lacks := lacking(state, g.GoEnv["GOMODCACHE"])
	for _, p := range g.Roots {
		if lacks(p) {
			out.Lacking = append(out.Lacking, p.PkgPath)
			for _, f := range p.Sources {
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
			for _, f := range append([]string{filepath.Join(p.Module.Dir, "go.mod")}, p.Sources...) {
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
		for _, f := range p.Sources {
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

// Compact makes a smaller record of the module in dir, one of ModuleDirs, from
// a run of all its packages with these options, Compare and Fresh.
func (r *Result) Compact(o Options, dir string, record *baseline.Record) (*baseline.Compaction, error) {
	// What is only recorded at the moment is still in the code.
	issues := slices.Clone(r.Issues)
	for i := range issues {
		if issues[i].Level == config.Shadow.String() {
			issues[i].Level = config.Error.String()
		}
	}
	found := baseline.Counts{
		Violations: countEntries(issues, r.modules())[dir],
		// Whatever the level of golyze/new-suppression, which hides none.
		Suppressions: r.Suppressed(func(Suppression) bool { return true })[dir],
	}
	sources, rules := map[string]*baseline.Source{}, r.RuleReader()
	return record.Compact(found, func(e baseline.Entry, suppressions bool) bool {
		// No run finds anything of a rule under its old name. What was approved for it
		// waits for golyze migrate, unless the rule was removed.
		if f, ok := linters.Gone(e.Rule); ok {
			return f.Now != ""
		}
		if sources[e.Dir] == nil {
			sources[e.Dir] = baseline.ReadSource(filepath.Join(dir, filepath.FromSlash(e.Dir)))
		}
		if suppressions {
			return r.sight.unread(e, sources[e.Dir], hasGoneRule)
		}
		return r.sight.misses(e, sources[e.Dir])
	}, baseline.Configs{Read: configReader(o, dir), Known: knownRule}, baseline.Rules{
		Parts: func(c *config.Config) []baseline.RulePart { return rules.partsOf(o.Dir, c) }, Beside: func(c *config.Config) []string { return besideFiles(o.Dir, c) }, Now: rules.now, Unmarked: rules.unmarked,
	})
}

// besideFiles lists the directories of the files that a configuration is made of, whose
// relative paths start at from.
func besideFiles(from string, c *config.Config) []string {
	var out []string
	for _, path := range c.Files {
		if !filepath.IsAbs(path) {
			path = filepath.Join(from, path)
		}
		if dir := filepath.Dir(path); !slices.Contains(out, dir) {
			out = append(out, dir)
		}
	}
	return out
}

// hasGoneRule reports whether a comment in a file waits for golyze migrate. Until
// then it is a mistake, and nothing counts for its other rules either.
func hasGoneRule(file string) bool {
	data, err := os.ReadFile(file)
	if err != nil {
		return true
	}
	_, changes := rename.UpgradeComments(data, linters.Gone)
	return len(changes) > 0
}

// configReader returns a function that reads a configuration of the module in
// dir as it is now, by the name that the baseline has for it, or nil when it is
// gone.
func configReader(o Options, dir string) func(name string) (*config.Config, error) {
	every, nearest := o.lookup().Every(), config.Nearest(Presets)
	return func(name string) (*config.Config, error) {
		if every != nil && ConfigName(o, dir, every.Path) == name {
			return every, nil
		}
		if name == baseline.GoMod {
			return goModConfig(dir)
		}
		path := filepath.Join(dir, filepath.FromSlash(name))
		if !config.Exists(path) {
			return nil, nil
		}
		return nearest.File(path)
	}
}

// misses reports whether the run could have left out findings of an entry that
// are in the code: where the rule is off or its premise does not hold, where
// the package or one that it imports does not type-check, and in files that the
// build, `ignores` or golyze leaves out.
func (s *sight) misses(e baseline.Entry, src *baseline.Source) bool {
	if e.Decl == baseline.FileMark+"go.mod" {
		file := filepath.Join(src.Dir, "go.mod")
		return src.Has(e) && (!s.files[file] || s.levelIn(e.Rule, file) == config.Off)
	}
	if e.Rule == linters.UnusedSuppression && s.silenced[report.Place{Dir: src.Dir, Decl: e.Decl, ExternalTest: e.Test}] {
		return true
	}
	aboutComments := e.Rule == linters.UnusedSuppression || e.Rule == linters.SuppressionReason
	return s.unread(e, src, func(file string) bool {
		return s.levelIn(e.Rule, file) == config.Off || aboutComments && hasGoneRule(file)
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
