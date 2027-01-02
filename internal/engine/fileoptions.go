package engine

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
)

// checkOptions are the options of a linter's checks, by check name, as
// .golyze.yaml writes them but for resolved paths.
type checkOptions map[string]map[string]any

// fileOptions are the enabled rules and their options. Configurations and
// their overrides can make them differ between files, while the linters keep
// options in variables: a run configures the linters with first, and checks
// again the packages with files that have others (see reruns).
type fileOptions struct {
	// checks are the rules that some configuration enables; enabled and isOn
	// are those of each.
	checks  []*linters.Check
	enabled map[*config.Config][]*linters.Check
	isOn    map[*config.Config]map[*linters.Check]bool
	local   *localRules
	// unbuilt: see unbuiltGoRules.
	unbuilt map[*config.Config]bool
	// first takes for each rule the options of the first entry that turns it
	// on, so an option that every file must agree on has its value from the
	// start.
	first map[*linters.Linter]checkOptions
	// varied are the linters whose options can differ between files.
	varied []*linters.Linter
	// apart are the Go rules that run in a round of their own, because a
	// built-in rule has their analyzer and one of the two has options.
	apart []*linters.Check
	// order is that in which the linters get their first options.
	order []*linters.Linter
}

// configureLinters checks the options of every entry of the enabled checks
// and configures the linters with the first ones.
func (f *fileOptions) configureLinters(configs []*config.Config) error {
	for _, chk := range f.checks {
		f.alignTurnedOn(configs, chk)
	}
	f.first = map[*linters.Linter]checkOptions{}
	var order []*linters.Linter
	withOptions := func(e entry) bool { return len(e.Options) > 0 }
	setsOptions := func(chk *linters.Check) bool {
		_, on := f.entries(configs, chk)
		return slices.ContainsFunc(on, withOptions)
	}
	for _, chk := range f.checks {
		builtins := slices.DeleteFunc(slices.Clone(f.local.shared[chk]), func(b *linters.Check) bool { return !slices.Contains(f.checks, b) })
		if len(builtins) > 0 && (setsOptions(chk) || slices.ContainsFunc(builtins, setsOptions)) {
			f.apart = append(f.apart, chk)
		}
	}
	var checked []func() error
	for _, chk := range f.checks {
		l := chk.Linter
		if f.first[l] == nil {
			f.first[l] = checkOptions{}
			order = append(order, l)
		}
		entries, on := f.entries(configs, chk)
		if len(on[0].Options) > 0 {
			f.first[l][chk.Name] = optionsOf(chk, on[0].Rule)
		}
		check := func() error {
			for _, e := range entries {
				if withOptions(e) {
					if err := l.Configure(checkOptions{chk.Name: optionsOf(chk, e.Rule)}); err != nil {
						return fmt.Errorf("%s: %w", e.place(), err)
					}
				}
			}
			return nil
		}
		// Turning a rule off, which most overrides do, makes no options
		// differ. That it is not on everywhere can, for rules that share a
		// setting with it.
		partly := slices.ContainsFunc(configs, func(c *config.Config) bool { return !f.on(c, chk) || c.Rules[chk.ID()].Level == config.Off })
		if !partly && len(entries) == 1 || !slices.ContainsFunc(entries, withOptions) {
			checked = append(checked, check)
			continue
		}
		if err := check(); err != nil {
			return err
		}
		if len(on) == 1 && !partly || !slices.ContainsFunc(on, withOptions) {
			continue
		}
		if err := sameUniform(chk, on); err != nil {
			return err
		}
		// Its options are uniform, so its own round has the only set.
		if !slices.Contains(f.apart, chk) && !slices.Contains(f.varied, l) {
			f.varied = append(f.varied, l)
		}
	}
	// The linters of rules that share flags all set them. The Go rules that run
	// apart come first and give the flags back, to have their options in their
	// own round only. The other Go rules come after the built-in linters, which
	// reset every flag of theirs.
	slices.SortStableFunc(order, func(a, b *linters.Linter) int {
		turn := func(l *linters.Linter) int {
			switch {
			case f.apartRule(l) != nil:
				return 0
			case l.Name != "local":
				return 1
			}
			return 2
		}
		return cmp.Compare(turn(a), turn(b))
	})
	f.order = order
	for _, l := range order {
		if err := f.configureFirst(l); err != nil {
			// Alone, the entry at fault tells where it is written.
			for _, check := range checked {
				if err := check(); err != nil {
					return err
				}
			}
			return err
		}
	}
	return nil
}

// alignTurnedOn gives the entries of chk that config.Lookup.Everywhere turned on the
// options that the rule has where it is on, when they must be the same in every file.
// golyze run does not ask that of an entry that is off. It changes the configurations,
// which are copies that Everywhere made.
func (f *fileOptions) alignTurnedOn(configs []*config.Config, chk *linters.Check) {
	id := chk.ID()
	var turnedOn []map[string]config.Rule
	var from config.Rule
	found := false
	add := func(rules map[string]config.Rule) {
		r, ok := rules[id]
		if !ok {
			return
		}
		if r.TurnedOn {
			turnedOn = append(turnedOn, rules)
		}
		if !found || from.TurnedOn && (!r.TurnedOn || len(from.Options) == 0) {
			from, found = r, true
		}
	}
	for _, c := range configs {
		if f.on(c, chk) {
			add(c.Rules)
			for _, o := range c.Overrides {
				add(o.Rules)
			}
		}
	}
	if len(turnedOn) == 0 || !slices.ContainsFunc(chk.Options(), func(o linters.Option) bool { return o.Uniform }) {
		return
	}
	for _, rules := range turnedOn {
		r := rules[id]
		// With the place, which a path in the options can be relative to.
		r.Options, r.Source, r.Line = from.Options, from.Source, from.Line
		rules[id] = r
	}
}

// apartRule returns the rule of l that runs apart, or nil.
func (f *fileOptions) apartRule(l *linters.Linter) *linters.Check {
	if i := slices.IndexFunc(f.apart, func(chk *linters.Check) bool { return chk.Linter == l }); i >= 0 {
		return f.apart[i]
	}
	return nil
}

// configureFirst gives l what it has in the first round.
func (f *fileOptions) configureFirst(l *linters.Linter) error {
	if err := l.Configure(f.first[l]); err != nil {
		return err
	}
	if chk := f.apartRule(l); chk != nil {
		return l.Configure(checkOptions{chk.Name: nil})
	}
	return nil
}

// sharesFlags reports whether l has a rule with the analyzer of a rule of
// another linter.
func (f *fileOptions) sharesFlags(l *linters.Linter) bool {
	for chk, builtins := range f.local.shared {
		if chk.Linter == l || slices.ContainsFunc(builtins, func(b *linters.Check) bool { return b.Linter == l }) {
			return true
		}
	}
	return false
}

// configDir stands, in an option of a Go rule, for the directory of the file that
// the option is written in.
const configDir = "${configDir}"

// optionsOf returns the options of an entry as the rule gets them. golyze does not
// know which flags of a Go rule take a path, so the entry says so.
func optionsOf(chk *linters.Check, r config.Rule) map[string]any {
	if !slices.Contains(GoRules, chk.Analyzer) || chk.Linter.Name != "local" {
		return r.Options
	}
	return withConfigDir(r)
}

// withConfigDir returns the options of an entry with configDir resolved.
func withConfigDir(r config.Rule) map[string]any {
	names := func(v any) bool { text, ok := v.(string); return ok && strings.Contains(text, configDir) }
	if !slices.ContainsFunc(slices.Collect(maps.Values(r.Options)), names) {
		return r.Options
	}
	out := maps.Clone(r.Options)
	for name, v := range out {
		if names(v) {
			out[name] = strings.ReplaceAll(v.(string), configDir, filepath.Dir(r.Source))
		}
	}
	return out
}

// entry is an entry of a rule, in a file or preset that a configuration
// extends or is.
type entry struct {
	config.Rule
	in *config.Config
}

// place names where the entry is written.
func (e entry) place() string {
	at := entryPlace(e.Rule)
	switch {
	case e.Line > 0:
		return at
	case e.in.Path == "":
		return at + " (the default without a " + config.FileName + ")"
	}
	return at + " in " + e.in.Path
}

// entries lists the entries of a check in the configurations that turn it on,
// each once however many extend the file it is in, and the entries among them
// that turn it on.
func (f *fileOptions) entries(configs []*config.Config, chk *linters.Check) (all, on []entry) {
	for _, c := range configs {
		if !f.on(c, chk) {
			continue
		}
		add := func(to []entry, rules []config.Rule) []entry {
			for _, r := range rules {
				if !slices.ContainsFunc(to, func(e entry) bool { return reflect.DeepEqual(e.Rule, r) }) {
					to = append(to, entry{r, c})
				}
			}
			return to
		}
		a, o := ruleEntries(c, chk.ID())
		all, on = add(all, a), add(on, o)
	}
	return all, on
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
func sameUniform(chk *linters.Check, entries []entry) error {
	for _, o := range chk.Options() {
		if !o.Uniform {
			continue
		}
		value := func(r entry) string {
			set := map[string]any{}
			if v, ok := optionsOf(chk, r.Rule)[o.Name]; ok {
				set[o.Name] = v
			}
			return chk.Linter.Signature(checkOptions{chk.Name: set}, chk.Name)
		}
		for _, e := range entries[1:] {
			if value(entries[0]) != value(e) {
				return fmt.Errorf("%s: the option %q cannot differ between files, but it does between %s and %s: give both entries the same value (an entry that leaves it out has the default), or turn the rule off in one",
					chk.ID(), o.Name, entries[0].place(), e.place())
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

// place is what decides the rules and the options in a file: its
// configuration, and the overrides that match.
type place struct {
	config    *config.Config
	overrides []int
}

func placeIn(c *config.Config, file string) place { return place{c, c.Matching(file)} }

// key identifies a place within a run.
func (p place) key() string { return fmt.Sprintf("%p %v", p.config, p.overrides) }

// in returns the options of a linter at a place. An entry that turns a rule
// off leaves them as they are, so that rules which share a setting with it
// keep theirs.
func (f *fileOptions) in(l *linters.Linter, at place) checkOptions {
	out := checkOptions{}
	for _, chk := range f.enabled[at.config] {
		if chk.Linter != l {
			continue
		}
		if r, _, ok := at.config.OptionsIn(chk.ID(), at.overrides); ok && len(r.Options) > 0 {
			out[chk.Name] = optionsOf(chk, r)
		}
	}
	return out
}

// reruns decides which checks run again, and with which options, so that each
// finding follows the options of the file it is in. A check runs again on the
// whole package, since it may look at several files, and only its findings in
// the files with those options are kept.
type reruns struct {
	*scope
	sets map[*linters.Linter][]*optionSet
	// places holds the place of a file that a package reports in, as a key of
	// index.
	places map[reportedFile]string
	// index holds, by place and check, the set the check runs with; a check
	// that is off there has none.
	index map[string]map[*linters.Check]int
	// again holds, by root and set, the checks that run again.
	again map[*load.Package]map[int][]*analysis.Analyzer
	max   int
	// own is the round of each rule that runs apart, and linters are those
	// that a round configures.
	own     map[*linters.Check]int
	linters []*linters.Linter
	// err is the first failure to configure a linter during the run.
	err error
}

type reportedFile struct {
	config *config.Config
	name   string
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
func newReruns(s *scope, roots []*load.Package) *reruns {
	if len(s.varied) == 0 && len(s.apart) == 0 {
		return nil
	}
	r := &reruns{
		scope:  s,
		sets:   map[*linters.Linter][]*optionSet{},
		places: map[reportedFile]string{},
		index:  map[string]map[*linters.Check]int{},
		again:  map[*load.Package]map[int][]*analysis.Analyzer{},
		own:    map[*linters.Check]int{},
	}
	for _, l := range s.varied {
		r.sets[l] = []*optionSet{newOptionSet(s.fileOptions, l, s.first[l])}
	}
	for _, p := range roots {
		var keys []string
		add := func(name string) string {
			key := r.key(name, p)
			if r.index[key] == nil {
				r.index[key] = r.resolve(placeIn(s.of(name, p), name))
			}
			return key
		}
		for _, name := range p.Sources {
			if key := add(name); !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
		r.again[p] = map[int][]*analysis.Analyzer{}
		for _, chk := range s.checks {
			if slices.Contains(s.apart, chk) {
				continue
			}
			for _, key := range keys {
				if i := r.index[key][chk]; i > 0 && !slices.Contains(r.again[p][i], chk.Analyzer) {
					r.again[p][i] = append(r.again[p][i], chk.Analyzer)
				}
			}
		}
	}
	r.planApart(roots)
	return r
}

// planApart gives the rules that run apart a round after those of the varied
// linters. They can share it, since no two of them have the same analyzer.
func (r *reruns) planApart(roots []*load.Package) {
	r.linters = slices.Clone(r.varied)
	round := 1
	for _, sets := range r.sets {
		round = max(round, len(sets))
	}
	for _, chk := range r.apart {
		options := r.first[chk.Linter]
		if len(options) == 0 {
			options = checkOptions{chk.Name: nil}
		}
		sets := make([]*optionSet, round+1)
		sets[round] = newOptionSet(r.fileOptions, chk.Linter, options)
		r.sets[chk.Linter], r.own[chk], r.max = sets, round, round
		r.linters = append(r.linters, chk.Linter)
		for _, p := range roots {
			if r.runsOn(chk, p) {
				r.again[p][round] = append(r.again[p][round], chk.Analyzer)
			}
		}
	}
}

// key identifies the place of a file that package p reports in.
func (r *reruns) key(file string, p *load.Package) string {
	at := reportedFile{r.of(file, p), file}
	k, ok := r.places[at]
	if !ok {
		k = placeIn(at.config, file).key()
		r.places[at] = k
	}
	return k
}

// resolve finds or adds the set of every varied check that is on at a place.
func (r *reruns) resolve(at place) map[*linters.Check]int {
	out := map[*linters.Check]int{}
	for _, l := range r.varied {
		here := newOptionSet(r.fileOptions, l, r.in(l, at))
		for _, chk := range r.enabled[at.config] {
			if chk.Linter != l || at.config.LevelIn(chk.ID(), at.overrides) == config.Off {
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
	if r == nil {
		return true
	}
	if round, ok := r.own[chk]; ok {
		return d.Rerun == round
	}
	// Another rule can run the analyzer of chk again.
	if !slices.Contains(r.varied, chk.Linter) {
		return d.Rerun == 0
	}
	for _, name := range []string{file, written} {
		i, ok := r.index[r.key(name, p)][chk]
		if ok && (i == 0 || slices.Contains(r.again[p][i], chk.Analyzer)) {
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
			Analyzers: func(p *load.Package) []*analysis.Analyzer { return r.again[p][i] },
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

// restore puts back the options of the first round between two waves. Linters
// that share flags reset each other's, so it configures all of them, in order.
func (r *reruns) restore() {
	for _, l := range r.order {
		if !slices.Contains(r.varied, l) && !r.sharesFlags(l) {
			continue
		}
		if err := r.configureFirst(l); err != nil && r.err == nil {
			r.err = err
		}
	}
}

// configure gives the linters the set i, where they have one.
func (r *reruns) configure(i int) {
	for _, l := range r.linters {
		if i < len(r.sets[l]) && r.sets[l][i] != nil {
			if err := l.Configure(r.sets[l][i].options); err != nil && r.err == nil {
				r.err = err
			}
		}
	}
}
