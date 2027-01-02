package cli

import (
	"bytes"
	"cmp"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/fix"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/rename"
	"github.com/golyze/golyze/internal/report"
)

var ruleDemoteCommand = command{
	name:  "rule demote",
	usage: "golyze rule demote [--config FILE]",
	about: "Lower style rules that are often judged not useful",
	setup: setupRuleDemote,
}

// setupRuleDemote is `golyze rule demote`: it lowers the style rules that are often
// judged not useful from error to warning.
func setupRuleDemote(fs *flag.FlagSet) runFunc {
	cfgPath := fs.String("config", "", "use this configuration for every file, as golyze run does")
	return func(inv invocation) int {
		fail := func(err error) int {
			printError(inv.stderr, err)
			return 2
		}
		dir, err := os.Getwd()
		if err != nil {
			return fail(err)
		}
		d, code, done := newDemoter(inv, *cfgPath, dir)
		if done {
			return code
		}
		var lowered []demotion
		kept := false
		for _, r := range d.judged() {
			u := r.sum()
			// Known also takes a rule of which every finding is judged.
			enough := u.Judged >= engine.SampleSize && u.AboveBar()
			if !enough {
				if elsewhere, err := d.setElsewhere(r.oneRule); err != nil {
					return fail(err)
				} else if !elsewhere {
					continue
				}
			}
			one, err := d.lower(r.oneRule, r.numbers())
			if why, ok := errors.AsType[*notLowered](err); ok {
				kept = true
				although := ""
				if enough {
					although = ", although " + r.numbers()
				}
				fmt.Fprintf(inv.stdout, "%s: stays at error%s: %s\n", escape.Text(r.id), although, escape.Line(why.Error()))
				continue
			} else if err != nil {
				return fail(err)
			}
			if one.id != "" {
				lowered = append(lowered, one)
			}
		}
		if len(lowered) == 0 {
			if kept {
				fmt.Fprintln(inv.stdout, "nothing to lower")
			} else {
				fmt.Fprintf(inv.stdout, "nothing to lower: that takes a style rule at error with at least %d committed judgments of its sample, more than 10%% of them not useful\n", engine.SampleSize)
			}
			return 0
		}
		if err := d.write(); err != nil {
			return fail(fmt.Errorf("no rule was lowered: %w", err))
		}
		rel := relativeTo(d.realDir)
		for _, one := range lowered {
			fmt.Fprintf(inv.stdout, "%s: error -> warning (%s)\n", escape.Text(one.id), one.numbers)
			places, err := d.places(one)
			if err != nil {
				return fail(err)
			}
			for _, p := range places {
				fmt.Fprintf(inv.stdout, "  %s:%d\n", escape.Text(rel(p.file)), p.line)
			}
		}
		return 0
	}
}

// notLowered says why a rule stays at error.
type notLowered struct{ error }

func (e *notLowered) Unwrap() error { return e.error }

func notLoweredf(format string, args ...any) error {
	return &notLowered{fmt.Errorf(format, args...)}
}

// oneRule is one rule: its ID, and the home of judging.homeOf, since two rules can
// have one ID.
type oneRule struct{ id, home string }

// demotion is a rule that is lowered, and files are those that its entries were
// lowered in.
type demotion struct {
	id, numbers string
	files       []string
}

// demoter lowers rules in the configurations of a module, or in those of the repository
// that are in no module. It keeps the files in memory until all of them can be written.
type demoter struct {
	// module is that module, or "", top the repository, and realDir the working
	// directory, all without symbolic links.
	module, top, realDir string
	cfgPath              string
	lookup               *config.Lookup
	// parts are the modules whose judgments count: this one, and those that take an
	// entry from its files.
	parts []*judgedPart
	// before and after are the texts of the files that change, by their real path.
	before, after map[string][]byte
}

// judgedPart is a module with its committed judgments.
type judgedPart struct {
	*judging
	// own: it is the module whose files are lowered.
	own bool
	// name is its directory, for a message.
	name string
	// paths are the configurations of the linted files, "" for golyze's default.
	paths     []string
	judgments []baseline.Judgment
	// measured has the rules that take their level from an entry that decides here.
	measured map[oneRule]engine.Usefulness
}

// newDemoter lints the modules whose judgments count. done and code are those of judge.
// Only what fails in the module of dir fails the command: another one is left out.
func newDemoter(inv invocation, cfgPath, dir string) (d *demoter, code int, done bool) {
	fail := func(err error) (*demoter, int, bool) {
		printError(inv.stderr, err)
		return nil, 2, true
	}
	lookup, err := configs(cfgPath)
	if err != nil {
		return fail(err)
	}
	root := load.ModuleRoot(dir)
	if root == "" && lookup.Path(dir) == "" {
		_, err := moduleFor(dir, "rule", "demote")
		return fail(err)
	}
	d = &demoter{realDir: pathname.Real(dir), cfgPath: cfgPath, lookup: lookup, before: map[string][]byte{}, after: map[string][]byte{}}
	top, files, err := changed.Committed(dir, func(file string) bool { return baseline.JudgedIn(file) != "" })
	if err != nil {
		return fail(err)
	}
	d.top = top
	maps.DeleteFunc(files, func(file string, _ []byte) bool { return !rename.Within(top, file) })
	var modules []string
	if root != "" {
		d.module = pathname.Real(root)
		modules = append(modules, root)
	}
	all, unreadable := baseline.JudgmentsIn(files)
	for _, path := range slices.Sorted(maps.Keys(unreadable)) {
		err := fmt.Errorf("%s: %w", escape.Text(path), unreadable[path])
		if pathname.Real(baseline.JudgedIn(path)) == d.module {
			return fail(err)
		}
		printError(inv.stderr, fmt.Errorf("a judgment does not count: %w", err))
	}
	modules = append(modules, d.others(all)...)
	// A Go rule of any module makes golyze start again as another one, which has to
	// get the environment that this one got.
	for _, module := range modules {
		if code, failed := lintWithGoRules(lookup, module, "rule demote", inv.line, inv.stderr); failed {
			return nil, code, true
		}
	}
	for _, module := range modules {
		p := &judgedPart{own: pathname.Real(module) == d.module, name: relativeTo(d.realDir)(pathname.Real(module))}
		if p.own {
			if code, ok := d.measure(inv, p, dir, module, all); !ok {
				return nil, code, true
			}
			d.parts = append(d.parts, p)
			continue
		}
		counts, command := false, escape.NewCommand("golyze", "run")
		measure := func() { _, counts = d.measure(inv, p, dir, module, all) }
		if outsideWorkspace(module) {
			command = escape.Command{}.Set("GOWORK", "off").With(command)
			if err := withoutWorkspace(measure); err != nil {
				return fail(err)
			}
		} else {
			measure()
		}
		if counts {
			d.parts = append(d.parts, p)
			continue
		}
		printError(inv.stderr, fmt.Errorf("the judgments of %s do not count, since golyze cannot lint it: %s says why; after a fix, run golyze rule demote again to count them", escape.Text(p.name), baseline.CommandAt(d.realDir, pathname.Real(module), command)))
	}
	if len(d.parts) == 0 && len(modules) > 0 {
		return nil, 2, true
	}
	return d, 0, false
}

// measure lints a module and measures its rules. It writes why it cannot, and then
// returns the exit code.
func (d *demoter) measure(inv invocation, p *judgedPart, dir, module string, all map[string][]baseline.Judgment) (code int, ok bool) {
	var done bool
	if p.judging, code, done = judge(inv, "rule demote", d.cfgPath, dir, module, ""); done {
		return code, false
	}
	err := func() (err error) {
		if p.paths, err = p.configs(); err != nil {
			return err
		}
		if p.judgments, err = p.judging.judgments(func(module string) ([]baseline.Judgment, error) { return all[pathname.Real(module)], nil }); err != nil {
			return err
		}
		if p.own {
			p.sayGone(inv.stderr, p.judgments)
		}
		p.measured, err = p.measuredFor(d)
		return err
	}()
	if err != nil {
		printError(inv.stderr, err)
		return 2, false
	}
	return 0, true
}

// others returns the other modules of the repository in which a style rule was judged
// that has its level from an entry that d can change.
func (d *demoter) others(all map[string][]baseline.Judgment) []string {
	found := map[string]bool{}
	for from, judgments := range all {
		if !load.IsModuleRoot(from) {
			continue // the module is gone
		}
		for _, g := range judgments {
			// As judging.unmatched.
			name, _ := g.Place()
			if !filepath.IsLocal(filepath.FromSlash(name)) {
				continue
			}
			dir := filepath.Dir(filepath.Join(from, filepath.FromSlash(name)))
			module := load.ModuleRoot(dir)
			if module == d.module || found[module] {
				continue
			}
			c, err := d.lookup.In(dir)
			if err != nil {
				found[module] = true // linting it says why
				continue
			}
			// A rule that golyze no longer has is none about style.
			if style, err := engine.IsStyle(c, g.Rule); err == nil && style && slices.ContainsFunc(atError(c, g.Rule), d.changes) {
				found[module] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(found))
}

// changes reports whether an entry is in a file of the module, which d can change. Those
// of another module are left to a run there, so that one place decides about an entry.
func (d *demoter) changes(r config.Rule) bool {
	path := pathname.RealParent(r.Source)
	return moduleAt(path) == d.module && rename.Within(d.top, path)
}

// moduleAt returns the directory of the module that a file is in, or "".
func moduleAt(file string) string {
	if module := load.ModuleRoot(filepath.Dir(file)); module != "" {
		return pathname.Real(module)
	}
	return ""
}

// configs returns the configurations that apply to the module.
func (p *judgedPart) configs() ([]string, error) {
	for _, module := range p.res.ModuleDirs {
		if pathname.Real(module) != pathname.Real(p.root) {
			continue
		}
		paths := slices.Clone(p.res.ModuleConfigs[module])
		for _, dir := range p.res.Packages[module] {
			if path := p.lookup.Path(dir); !slices.Contains(paths, path) {
				paths = append(paths, path)
			}
		}
		return paths, nil
	}
	return nil, fmt.Errorf("go did not list the module in %s", escape.Text(p.root))
}

// moduleShare is what one module says about a rule.
type moduleShare struct {
	engine.Usefulness
	part *judgedPart
}

// judgedRule is a rule with what each module says about it whose judgments count.
type judgedRule struct {
	oneRule
	shares []moduleShare
}

func (r judgedRule) sum() engine.Usefulness {
	var out engine.Usefulness
	for _, s := range r.shares {
		out.Judged, out.NotUseful = out.Judged+s.Judged, out.NotUseful+s.NotUseful
	}
	return out
}

// numbers are those that speak for lowering the rule.
func (r judgedRule) numbers() string {
	var each []string
	others := false
	for _, s := range r.shares {
		if s.Judged > 0 {
			each = append(each, fmt.Sprintf("%d of %d in %s", s.NotUseful, s.Judged, escape.Text(s.part.name)))
			others = others || !s.part.own
		}
	}
	u := r.sum()
	out := fmt.Sprintf("%d of %d judged findings are not useful", u.NotUseful, u.Judged)
	if others {
		out += ": " + strings.Join(each, ", ")
	}
	return out
}

// judged returns the rules at error that have judgments, by ID.
func (d *demoter) judged() []judgedRule {
	shares := map[oneRule][]moduleShare{}
	for _, p := range d.parts {
		for rule, u := range p.measured {
			shares[rule] = append(shares[rule], moduleShare{u, p})
		}
	}
	var out []judgedRule
	for rule, of := range shares {
		out = append(out, judgedRule{rule, of})
	}
	slices.SortFunc(out, func(a, b judgedRule) int { return cmp.Or(strings.Compare(a.id, b.id), strings.Compare(a.home, b.home)) })
	return out
}

// measuredFor returns what the judgments of the module say about each rule that it takes
// at error from an entry that decides in d.
func (p *judgedPart) measuredFor(d *demoter) (map[oneRule]engine.Usefulness, error) {
	out := map[oneRule]engine.Usefulness{}
	ids := judgedRules(p.judgments)
	slices.Sort(ids)
	for _, id := range slices.Compact(ids) {
		linter, _, _ := strings.Cut(id, "/")
		if report.AboutGolyze(linter, id) {
			continue
		}
		_, rules, err := p.judgedFor(id, p.judgments, nil)
		if err != nil {
			return nil, err
		}
		for _, of := range rules {
			rule := oneRule{id, of.home}
			for _, path := range p.paths {
				c, err := p.lookup.File(path)
				if err != nil {
					return nil, err
				}
				if p.has(c, rule) && p.takes(c, id, d) {
					out[rule] = engine.Measure(p.root, of.Current, of.Others)
					break
				}
			}
		}
	}
	return out, nil
}

// has reports whether the rule with an ID is this one for a configuration of the module.
func (p *judgedPart) has(c *config.Config, rule oneRule) bool {
	return rule.home == "" || p.homeIn(c, rule.id) == rule.home
}

// takes reports whether a configuration of the module has a rule at error by an entry
// that decides here: in the module of d by any, and in another one by those of d.
func (p *judgedPart) takes(c *config.Config, id string, d *demoter) bool {
	return slices.ContainsFunc(atError(c, id), func(r config.Rule) bool { return p.own || d.changes(r) })
}

// lower takes a rule from error to warning wherever a configuration of the module has
// it so, in all places or, with a notLowered, in none. The result has no ID when none
// has it at error.
func (d *demoter) lower(rule oneRule, numbers string) (demotion, error) {
	id := rule.id
	before, after := maps.Clone(d.before), maps.Clone(d.after)
	was, err := d.lookup.Edited(d.after, engine.Presets)
	if err != nil {
		return demotion{}, err
	}
	paths, shared, err := d.split(was, rule)
	if err != nil {
		return demotion{}, err
	}
	if at, err := d.marked(was, paths, id); err != nil || !at {
		return demotion{}, err
	}
	now := was
	for {
		done, err := d.lowerOne(now, paths, shared, id, before, after)
		if err != nil {
			return demotion{}, err
		}
		if done {
			break
		}
		if now, err = d.lookup.Edited(after, engine.Presets); err != nil {
			return demotion{}, err
		}
	}
	var files []string
	for file, text := range after {
		if !bytes.Equal(text, d.after[file]) {
			files = append(files, file)
		}
	}
	d.before, d.after = before, after
	return demotion{id, numbers, files}, nil
}

// setElsewhere reports whether a style rule has its level from a file of the repository
// that only a run in another directory lowers, whatever the judgments here say.
func (d *demoter) setElsewhere(rule oneRule) (bool, error) {
	paths, _, err := d.split(d.lookup, rule)
	if err != nil {
		return false, err
	}
	if _, err := d.marked(d.lookup, paths, rule.id); err != nil {
		if _, ok := errors.AsType[*notLowered](err); ok {
			return false, nil
		}
		return false, err
	}
	for _, path := range paths {
		c, err := d.lookup.File(path)
		if err != nil {
			return false, err
		}
		if slices.ContainsFunc(atError(c, rule.id), func(r config.Rule) bool { return !d.changes(r) && !d.commandFor(c, rule.id, r).IsZero() }) {
			return true, nil
		}
	}
	return false, nil
}

// commandFor returns the command that lowers an entry of another module, which gives a
// rule its level under a configuration, if one does.
func (d *demoter) commandFor(c *config.Config, id string, r config.Rule) (none escape.Command) {
	path := pathname.RealParent(r.Source)
	if !rename.Within(d.top, path) {
		return none
	}
	module := moduleAt(path)
	to := cmp.Or(module, filepath.Dir(path))
	// A module lowers all entries of its own configuration or none.
	if pathname.RealParent(d.lookup.Path(to)) == pathname.RealParent(c.Path) &&
		slices.ContainsFunc(atError(c, id), func(r config.Rule) bool { return moduleAt(pathname.RealParent(r.Source)) != module }) {
		return none
	}
	command := escape.NewCommand("golyze", "rule", "demote")
	if d.cfgPath != "" {
		cfg := d.cfgPath
		if !filepath.IsAbs(cfg) {
			if rel, err := filepath.Rel(pathname.Real(to), filepath.Join(d.realDir, cfg)); err == nil {
				cfg = rel
			}
		}
		command = command.Flag("--config", cfg)
	}
	return baseline.CommandAt(d.realDir, to, command)
}

// split returns the configurations that have the rule by an entry that decides here, and
// the entries at error that the others, which have another rule with its ID, take from a
// file.
func (d *demoter) split(lookup *config.Lookup, rule oneRule) (paths []string, shared map[loweredAt]bool, err error) {
	shared = map[loweredAt]bool{}
	for _, p := range d.parts {
		for _, path := range p.paths {
			c, err := lookup.File(path)
			if err != nil {
				return nil, nil, err
			}
			if !p.takes(c, rule.id, d) || slices.Contains(paths, path) {
				continue
			}
			if p.has(c, rule) {
				paths = append(paths, path)
				continue
			}
			for _, r := range atError(c, rule.id) {
				shared[loweredAt{pathname.RealParent(r.Source), r.Line}] = true
			}
		}
	}
	return paths, shared, nil
}

// atError returns the entries that give a rule the level error under a configuration.
func atError(c *config.Config, id string) []config.Rule {
	var out []config.Rule
	for _, r := range append([]config.Rule{c.Rules[id]}, overriding(c, id)...) {
		if r.Level == config.Error {
			out = append(out, r)
		}
	}
	return out
}

// overriding returns the entries for a rule in the overrides of files.
func overriding(c *config.Config, id string) []config.Rule {
	var out []config.Rule
	for _, o := range c.Overrides {
		if r, ok := o.Rules[id]; ok && !fromPreset(r) {
			out = append(out, r)
		}
	}
	return out
}

func fromPreset(r config.Rule) bool { return r.Line == 0 && config.IsPreset(r.Source) }

// marked returns a notLowered unless every configuration that has the rule at error
// marks it as one about style. at is false when none has it so.
func (d *demoter) marked(lookup *config.Lookup, paths []string, id string) (at bool, err error) {
	// The entries without the mark: under rules, and in overrides of a
	// configuration that has none under rules, where the mark cannot be.
	var rules, overrides []config.Rule
	unmarked, anywhere := false, false
	for _, path := range paths {
		c, err := lookup.File(path)
		if err != nil {
			return false, err
		}
		is, err := engine.IsStyle(c, id)
		if err != nil {
			return false, err
		}
		r := c.Rules[id]
		// A mark that a later entry replaced is one that a reader of its file sees.
		for p := &r; p != nil; p = p.Replaces {
			anywhere = anywhere || p.Style != nil && *p.Style
		}
		set := atError(c, id)
		if len(set) == 0 {
			continue
		}
		at = true
		switch {
		case is:
			continue
		case r.Source != "":
			rules = append(rules, r)
		default:
			// set begins with the entry under rules only when that is at error.
			overrides = append(overrides, set...)
		}
		unmarked = true
	}
	switch {
	case !unmarked:
		return at, nil
	case !anywhere:
		return at, notLoweredf("it is not marked as a style rule")
	}
	var why []string
	if len(rules) > 0 {
		names, verb := d.entries(rules)
		why = append(why, fmt.Sprintf("%s %s it without style: true", names, verb))
	}
	if len(overrides) > 0 {
		names, verb := d.entries(overrides)
		why = append(why, fmt.Sprintf("%s %s it in overrides, with no entry under rules that has style: true", names, verb))
	}
	return at, notLoweredf("%s", strings.Join(why, "; "))
}

// entries names each entry once, and returns the form of "set" that follows.
func (d *demoter) entries(rules []config.Rule) (names, verb string) {
	var at []loweredAt
	for _, r := range rules {
		at = append(at, loweredAt{d.name(r.Source), r.Line})
	}
	slices.SortFunc(at, func(a, b loweredAt) int { return cmp.Or(strings.Compare(a.file, b.file), a.line-b.line) })
	var out []string
	for _, p := range slices.Compact(at) {
		out = append(out, fmt.Sprintf("%s:%d", p.file, p.line))
	}
	if last := len(out) - 1; last > 0 {
		return strings.Join(out[:last], ", ") + " and " + out[last], "set"
	}
	return out[0], "sets"
}

// lowerOne lowers one entry, since one text can stand for several entries. done tells
// that there is none. No preset has a style rule, so every entry is in a file.
func (d *demoter) lowerOne(lookup *config.Lookup, paths []string, shared map[loweredAt]bool, id string, before, after map[string][]byte) (done bool, err error) {
	for _, path := range paths {
		c, err := lookup.File(path)
		if err != nil {
			return false, err
		}
		own := slices.ContainsFunc(d.parts, func(p *judgedPart) bool { return p.own && slices.Contains(p.paths, path) })
		for _, r := range atError(c, id) {
			if !own && !d.changes(r) {
				continue // an entry of that module, for some of its files
			}
			if shared[loweredAt{pathname.RealParent(r.Source), r.Line}] {
				return false, notLoweredf("%s:%d sets it for another rule with this ID too", d.name(r.Source), r.Line)
			}
			if !d.changes(r) {
				outside := fmt.Sprintf("%s:%d sets it, which is outside this module", d.name(r.Source), r.Line)
				if command := d.commandFor(c, id, r); !command.IsZero() {
					outside += "; to count the judgments of every module that it applies to, run: " + command.Raw()
				}
				return false, notLoweredf("%s", outside)
			}
			return false, d.edit(r.Source, r.Line, before, after, func(text []byte) ([]byte, error) { return rename.Lower(text, id, r.Line) })
		}
	}
	return true, nil
}

// name is the path of a file for a message, with its line unless that is 0.
func (d *demoter) name(file string) string {
	return relativeTo(d.realDir)(pathname.RealParent(file))
}

func (d *demoter) edit(file string, line int, before, after map[string][]byte, change func([]byte) ([]byte, error)) error {
	at := d.name(file)
	if line > 0 {
		at = fmt.Sprintf("%s:%d", at, line)
	}
	path := pathname.RealParent(file)
	if info, err := os.Lstat(path); err != nil {
		return err
	} else if !info.Mode().IsRegular() {
		return notLoweredf("%s sets it, and golyze writes no file through a symbolic link", at)
	}
	text, ok := after[path]
	if !ok {
		var err error
		if text, err = os.ReadFile(path); err != nil {
			return err
		}
		before[path] = text
	}
	out, err := change(text)
	if err != nil {
		return notLoweredf("%s sets it: %w", at, err)
	}
	after[path] = out
	return nil
}

// loweredAt is the place of an entry.
type loweredAt struct {
	file string
	line int
}

func (d *demoter) places(one demotion) ([]loweredAt, error) {
	var out []loweredAt
	for _, file := range slices.SortedFunc(slices.Values(one.files), func(a, b string) int { return cmp.Or(len(a)-len(b), strings.Compare(a, b)) }) {
		lines, err := rename.Lowered(d.before[file], d.after[file], one.id)
		if err != nil {
			return nil, err
		}
		for _, line := range lines {
			out = append(out, loweredAt{file, line})
		}
	}
	return out, nil
}

// write writes the configurations, all or none.
func (d *demoter) write() error {
	edits := map[string]fix.File{}
	for file, text := range d.after {
		edits[file] = fix.File{Name: file, Before: d.before[file], After: text}
	}
	defer holdSignals()()
	return fix.WriteAll(fix.Batch{Top: d.top, Files: sortedEdits(edits)})
}
