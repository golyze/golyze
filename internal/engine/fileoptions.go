package engine

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
)

// checkOptions are the options of a linter's checks, by check name, as
// golyze.yaml writes them but for resolved paths.
type checkOptions map[string]map[string]any

// fileOptions are the options of the enabled rules. Overrides can make them
// differ between files, while the linters keep them in variables: a run
// configures the linters with first, and checks again the packages with files
// that have others (see reruns).
type fileOptions struct {
	config *config.Config
	checks []*linters.Check
	// first takes for each rule the options of the first entry that turns it
	// on, so an option that every file must agree on has its value from the
	// start.
	first map[*linters.Linter]checkOptions
	// varied are the linters whose options can differ between files.
	varied []*linters.Linter
}

// configureLinters checks the options of every entry of the enabled checks
// and configures the linters with the first ones.
func configureLinters(c *config.Config, checks []*linters.Check) (*fileOptions, error) {
	f := &fileOptions{config: c, checks: checks, first: map[*linters.Linter]checkOptions{}}
	var order []*linters.Linter
	for _, chk := range checks {
		l := chk.Linter
		if f.first[l] == nil {
			f.first[l] = checkOptions{}
			order = append(order, l)
		}
		entries, on := ruleEntries(c, chk.ID())
		if len(on[0].Options) > 0 {
			f.first[l][chk.Name] = resolvePaths(chk, on[0].Options, filepath.Dir(on[0].Source))
		}
		withOptions := func(r config.Rule) bool { return len(r.Options) > 0 }
		_, everywhere := c.Rules[chk.ID()]
		if everywhere && len(entries) == 1 || !slices.ContainsFunc(entries, withOptions) {
			continue
		}
		for _, e := range entries {
			if withOptions(e) {
				if err := l.Configure(checkOptions{chk.Name: resolvePaths(chk, e.Options, filepath.Dir(e.Source))}); err != nil {
					return nil, fmt.Errorf("%s: %w", entryPlace(e), err)
				}
			}
		}
		// Turning a rule off, which most overrides do, makes no options differ.
		inOverride := len(on) > 1 || c.Rules[chk.ID()].Level == config.Off
		if !inOverride || !slices.ContainsFunc(on, withOptions) {
			continue
		}
		if err := sameUniform(chk, on); err != nil {
			return nil, err
		}
		if !slices.Contains(f.varied, l) {
			f.varied = append(f.varied, l)
		}
	}
	for _, l := range order {
		if err := l.Configure(f.first[l]); err != nil {
			return nil, err
		}
	}
	return f, nil
}

// ruleEntries lists the entries of a rule under rules and overrides, and
// those among them that turn it on.
func ruleEntries(c *config.Config, id string) (all, on []config.Rule) {
	add := func(rules map[string]config.Rule) {
		if r, ok := rules[id]; ok {
			all = append(all, r)
			if r.Level != config.Off {
				on = append(on, r)
			}
		}
	}
	add(c.Rules)
	for _, o := range c.Overrides {
		add(o.Rules)
	}
	return all, on
}

// sameUniform returns an error when entries give a uniform option of the
// check different values. It does not look at which files the entries apply
// to, so that a configuration does not start to fail with a new file.
func sameUniform(chk *linters.Check, entries []config.Rule) error {
	for _, o := range chk.Options() {
		if !o.Uniform {
			continue
		}
		value := func(r config.Rule) string {
			set := map[string]any{}
			if v, ok := r.Options[o.Name]; ok {
				set[o.Name] = v
			}
			return chk.Linter.Signature(checkOptions{chk.Name: set}, chk.Name)
		}
		for _, e := range entries[1:] {
			if value(entries[0]) != value(e) {
				return fmt.Errorf("%s: the option %q cannot differ between files, but it does between %s and %s: give both entries the same value (an entry that leaves it out has the default), or turn the rule off in one",
					chk.ID(), o.Name, entryPlace(entries[0]), entryPlace(e))
			}
		}
	}
	return nil
}

// entryPlace names where an entry is written.
func entryPlace(r config.Rule) string {
	if r.Line == 0 {
		return r.Source
	}
	return fmt.Sprintf("%s:%d", r.Source, r.Line)
}

// in returns the options of a linter in the files these overrides apply to.
// An entry that turns a rule off leaves them as they are, so that rules which
// share a setting with it keep theirs.
func (f *fileOptions) in(l *linters.Linter, overrides []int) checkOptions {
	out := checkOptions{}
	for _, chk := range f.checks {
		if chk.Linter != l {
			continue
		}
		if r, _, ok := f.config.OptionsIn(chk.ID(), overrides); ok && len(r.Options) > 0 {
			out[chk.Name] = resolvePaths(chk, r.Options, filepath.Dir(r.Source))
		}
	}
	return out
}

// reruns decides which checks run again, and with which options, so that each
// finding follows the options of the file it is in. A check runs again on the
// whole package, since it may look at several files, and only its findings in
// the files with those options are kept.
type reruns struct {
	*fileOptions
	sets map[*linters.Linter][]*optionSet
	// files holds the overrides that apply to a file, as a key of sets.
	files map[string]string
	// index holds, by key and check, the set the check runs with; a check
	// that is off there has none.
	index map[string]map[*linters.Check]int
	// on holds, by root and set, the checks that run again.
	on  map[*load.Package]map[int][]*analysis.Analyzer
	max int
	// err is the first failure to configure a linter during the run.
	err error
}

// optionSet is one set of options; signatures identifies, by check name, the
// options that the check's findings depend on.
type optionSet struct {
	options    checkOptions
	signatures map[string]string
}

func newOptionSet(f *fileOptions, l *linters.Linter, options checkOptions) *optionSet {
	s := &optionSet{options: options, signatures: map[string]string{}}
	for _, chk := range f.checks {
		if chk.Linter == l {
			s.signatures[chk.Name] = l.Signature(options, chk.Name)
		}
	}
	if !l.Independent {
		// Not only the enabled checks: one that is off in these files can
		// hold an option that the others read.
		all := ""
		for _, name := range slices.Sorted(maps.Keys(options)) {
			all += name + ":\n" + l.Signature(options, name)
		}
		for name := range s.signatures {
			s.signatures[name] = all
		}
	}
	return s
}

// newReruns plans the reruns on the roots; nil when no options differ.
func newReruns(f *fileOptions, roots []*load.Package) *reruns {
	if len(f.varied) == 0 {
		return nil
	}
	r := &reruns{
		fileOptions: f,
		sets:        map[*linters.Linter][]*optionSet{},
		files:       map[string]string{},
		index:       map[string]map[*linters.Check]int{},
		on:          map[*load.Package]map[int][]*analysis.Analyzer{},
	}
	for _, l := range f.varied {
		r.sets[l] = []*optionSet{newOptionSet(f, l, f.first[l])}
	}
	for _, p := range roots {
		names := p.Sources
		if p.Module != nil && p.Module.Main {
			// Some checks report in it.
			names = append(slices.Clone(names), filepath.Join(p.Module.Dir, "go.mod"))
		}
		var keys []string
		for _, name := range names {
			key := r.key(name)
			if r.index[key] == nil {
				r.index[key] = r.resolve(f.config.Matching(name))
			}
			if !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
		r.on[p] = map[int][]*analysis.Analyzer{}
		for _, chk := range f.checks {
			for _, key := range keys {
				if i := r.index[key][chk]; i > 0 && !slices.Contains(r.on[p][i], chk.Analyzer) {
					r.on[p][i] = append(r.on[p][i], chk.Analyzer)
				}
			}
		}
	}
	return r
}

func (r *reruns) key(file string) string {
	k, ok := r.files[file]
	if !ok {
		k = fmt.Sprint(r.config.Matching(file))
		r.files[file] = k
	}
	return k
}

// resolve finds or adds the set of every varied check in the files these
// overrides apply to.
func (r *reruns) resolve(overrides []int) map[*linters.Check]int {
	out := map[*linters.Check]int{}
	for _, l := range r.varied {
		here := newOptionSet(r.fileOptions, l, r.in(l, overrides))
		for _, chk := range r.checks {
			if chk.Linter != l || r.config.LevelIn(chk.ID(), overrides) == config.Off {
				continue
			}
			i := slices.IndexFunc(r.sets[l], func(s *optionSet) bool { return s.signatures[chk.Name] == here.signatures[chk.Name] })
			if i < 0 {
				i = len(r.sets[l])
				r.sets[l] = append(r.sets[l], here)
				r.max = max(r.max, i)
			}
			out[chk] = i
		}
	}
	return out
}

// applies reports whether a check's diagnostic comes from the run with the
// options of the file it is in. A //line directive can name a file with
// options that the package did not run with; written, the file that holds the
// directive, then decides.
func (r *reruns) applies(p *load.Package, chk *linters.Check, d driver.Diagnostic, file, written string) bool {
	if r == nil || !slices.Contains(r.varied, chk.Linter) {
		return true
	}
	for _, name := range []string{file, written} {
		i, ok := r.index[r.key(name)][chk]
		if ok && (i == 0 || slices.Contains(r.on[p][i], chk.Analyzer)) {
			return d.Rerun == i
		}
	}
	return d.Rerun == 0
}

// driver returns the reruns for driver.Options, and the analyzers that run
// again with the checks that require them.
func (r *reruns) driver() ([]driver.Rerun, map[*analysis.Analyzer]bool) {
	if r == nil || r.max == 0 {
		return nil, nil
	}
	var out []driver.Rerun
	for i := 1; i <= r.max; i++ {
		out = append(out, driver.Rerun{
			Prepare:   func() { r.configure(i) },
			Analyzers: func(p *load.Package) []*analysis.Analyzer { return r.on[p][i] },
		})
	}
	own := map[*analysis.Analyzer]bool{}
	for l, sets := range r.sets {
		if len(sets) > 1 {
			for a := range l.OwnRequirements() {
				own[a] = true
			}
		}
	}
	return out, own
}

// configure gives the linters the set i, where they have one.
func (r *reruns) configure(i int) {
	for _, l := range r.varied {
		if i < len(r.sets[l]) {
			if err := l.Configure(r.sets[l][i].options); err != nil && r.err == nil {
				r.err = err
			}
		}
	}
}
