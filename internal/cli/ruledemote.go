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
		root, err := moduleRootOf(dir)
		if err != nil {
			return fail(err)
		}
		j, code, done := judge(inv, "rule demote", *cfgPath, dir, root, "")
		if done {
			return code
		}
		d, err := newDemoter(j)
		if err != nil {
			return fail(err)
		}
		files, err := changed.Committed(root, baseline.FeedbackDir(root))
		if err != nil {
			return fail(err)
		}
		judgments, err := baseline.JudgmentsIn(files)
		if err != nil {
			return fail(err)
		}
		ids := judgedRules(judgments)
		slices.Sort(ids)
		var lowered []demotion
		kept := false
		for _, id := range slices.Compact(ids) {
			linter, _, _ := strings.Cut(id, "/")
			if report.AboutGolyze(linter, id) {
				continue
			}
			_, rules, err := j.judgedFor(id, judgments, nil)
			if err != nil {
				return fail(err)
			}
			for _, of := range rules {
				u := engine.Measure(j.root, of.current, of.others)
				// Known also takes a rule of which every finding is judged.
				if u.Judged < engine.SampleSize || !u.AboveBar() {
					continue
				}
				numbers := fmt.Sprintf("%d of %d judged findings are not useful", u.NotUseful, u.Judged)
				one, err := d.lower(oneRule{id, of.home}, numbers)
				if why, ok := errors.AsType[*notLowered](err); ok {
					kept = true
					fmt.Fprintf(inv.stdout, "%s: stays at error, although %s: %s\n", escape.Text(id), numbers, escape.Line(why.Error()))
					continue
				} else if err != nil {
					return fail(err)
				}
				if one.id != "" {
					lowered = append(lowered, one)
				}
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

// demoter lowers rules in the configurations of a module. It keeps the files in
// memory until all of them can be written.
type demoter struct {
	// module is the directory as go names it. top is the same, and realDir the
	// working directory, without symbolic links.
	module, top, realDir string
	lookup               *config.Lookup
	j                    *judging
	// paths are the configurations of the linted files, "" for golyze's default.
	paths []string
	// before and after are the texts of the files that change, by their real path.
	before, after map[string][]byte
}

func newDemoter(j *judging) (*demoter, error) {
	d := &demoter{top: real(j.root), realDir: real(j.dir), lookup: j.lookup, j: j, before: map[string][]byte{}, after: map[string][]byte{}}
	for _, dir := range j.res.ModuleDirs {
		if real(dir) == d.top {
			d.module = dir
		}
	}
	if d.module == "" {
		return nil, fmt.Errorf("go did not list the module in %s", escape.Text(j.root))
	}
	d.paths = slices.Clone(j.res.ModuleConfigs[d.module])
	for _, dir := range j.res.Packages[d.module] {
		if path := d.lookup.Path(dir); !slices.Contains(d.paths, path) {
			d.paths = append(d.paths, path)
		}
	}
	return d, nil
}

// lower takes a rule from error to warning wherever a configuration of the module has
// it so, in all places or, with a notLowered, in none. The result has no ID when none
// has it at error.
func (d *demoter) lower(rule oneRule, numbers string) (demotion, error) {
	id := rule.id
	if len(d.after) > 0 {
		// The lines of the files as they are, for the reason why it stays at error.
		alone := *d
		alone.before, alone.after = map[string][]byte{}, map[string][]byte{}
		if _, err := alone.lower(rule, numbers); err != nil {
			return demotion{}, err
		}
	}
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

// split returns the configurations that have the rule, and the entries at error
// that the others, which have another rule with its ID, take from a file.
func (d *demoter) split(lookup *config.Lookup, rule oneRule) (paths []string, shared map[loweredAt]bool, err error) {
	shared = map[loweredAt]bool{}
	for _, path := range d.paths {
		c, err := lookup.File(path)
		if err != nil {
			return nil, nil, err
		}
		if rule.home == "" || d.j.homeIn(c, rule.id) == rule.home {
			paths = append(paths, path)
			continue
		}
		for _, r := range atError(c, rule.id) {
			shared[loweredAt{config.RealPath(r.Source), r.Line}] = true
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

func fromPreset(r config.Rule) bool { return r.Line == 0 && strings.HasPrefix(r.Source, "golyze:") }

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

// lowerOne lowers one entry, since the lines of the others can move with it. done
// tells that there is none.
//
// Those in files come first: they stay on their lines, and an entry for a preset
// takes up new ones.
func (d *demoter) lowerOne(lookup *config.Lookup, paths []string, shared map[loweredAt]bool, id string, before, after map[string][]byte) (done bool, err error) {
	var preset *config.Config
	for _, path := range paths {
		c, err := lookup.File(path)
		if err != nil {
			return false, err
		}
		for _, r := range atError(c, id) {
			if !fromPreset(r) {
				if shared[loweredAt{config.RealPath(r.Source), r.Line}] {
					return false, notLoweredf("%s:%d sets it for another rule with this ID too", d.name(r.Source), r.Line)
				}
				return false, d.edit(r.Source, r.Line, before, after, func(text []byte) ([]byte, error) { return rename.Lower(text, id, r.Line) })
			}
			if preset == nil {
				preset = c
			}
		}
	}
	if c := preset; c != nil {
		r := c.Rules[id]
		if c.Path == "" {
			return false, notLoweredf("%s sets it for files without a .golyze.yaml, which golyze init writes", r.Source)
		}
		if r.NotInTests {
			// The entry would need an override that turns the rule off in test files, and
			// that would win in every file that extends this one.
			return false, notLoweredf("%s sets it for all files but tests, which one entry in %s cannot say: write the level and an override there", r.Source, d.name(c.Path))
		}
		return false, d.edit(c.Path, 0, before, after, func(text []byte) ([]byte, error) { return rename.AddWarning(text, id) })
	}
	return true, nil
}

// name is the path of a file for a message, with its line unless that is 0.
func (d *demoter) name(file string) string {
	return relativeTo(d.realDir)(config.RealPath(file))
}

func (d *demoter) edit(file string, line int, before, after map[string][]byte, change func([]byte) ([]byte, error)) error {
	at := d.name(file)
	if line > 0 {
		at = fmt.Sprintf("%s:%d", at, line)
	}
	path := config.RealPath(file)
	// Another module can go by the file too, and nobody judged the rule there.
	if in := load.ModuleRoot(filepath.Dir(path)); in == "" || real(in) != d.top || !rename.Within(d.top, path) {
		return notLoweredf("%s sets it, which is outside this module", at)
	}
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
