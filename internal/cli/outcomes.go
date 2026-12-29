package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/outcomes"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/suppress"
)

// noteOutcomes notes on the machine what became of the findings that earlier runs
// with --new showed in this checkout, and those that this one shows.
//
// A finding ends only when this run looked for it: under the same configuration
// file and build, in a module that it linted as a whole, in a package that it
// analyzed, on the same branch. --rules and targets narrow what a run shows and
// not what it looks for (see runChanged).
func noteOutcomes(o engine.Options, cfgPath string, cmp *comparison, shown []report.Issue, start time.Time) error {
	state := outcomes.DefaultDir()
	if state == "" {
		return errors.New("there is no directory for them")
	}
	if cfgPath != "" {
		cfgPath = real(absoluteIn(o.Dir, cfgPath))
	}
	modules, err := modulesToNote(state, cmp.now, shown)
	if len(modules) == 0 {
		return err // most runs: nothing is open, and nothing is new
	}
	n := &noting{
		options: o, cmp: cmp, start: start, today: outcomes.Day(start),
		rules: cmp.now.RuleReader(), texts: map[string]*sourceText{}, linted: map[string]bool{}, untyped: map[string]bool{},
		states: map[[2]string]string{},
		view:   hashOf(cfgPath, cmp.now.GoBuild),
	}
	n.commit, n.branch = cmp.repo.Head()
	found := map[string][]*foundNow{}
	all := map[foundAt]*foundNow{}
	add := func(issues []report.Issue, mark func(*foundNow)) {
		for _, is := range issues {
			module, e, ok := cmp.now.EntryOf(is)
			// As for golyze feedback, the rules about golyze's comments and
			// configuration are none to judge.
			if !ok || report.AboutGolyze(is.Linter, is.Rule) {
				continue
			}
			written := is.Written()
			at := foundAt{e.Anywhere(), written.Filename, written.Line}
			if all[at] == nil {
				all[at] = &foundNow{foundAt: at}
				found[module] = append(found[module], all[at])
			}
			mark(all[at])
		}
	}
	add(cmp.now.Issues, func(*foundNow) {})
	add(cmp.everyAdded, func(f *foundNow) { f.added = true })
	add(shown, func(f *foundNow) { f.shown = true })
	errs := []error{err}
	for _, module := range modules {
		errs = append(errs, module.in.Update(module.checkout, func(open []outcomes.Open, c *outcomes.Changes) []outcomes.Open {
			return n.settle(module.dir, found[module.dir], open, c)
		}))
	}
	return errors.Join(errs...)
}

// foundAt is where a run found something of a rule, in a file as written.
type foundAt struct {
	entry baseline.Entry // of a declaration that can move to another file
	file  string
	line  int
}

type foundNow struct {
	foundAt
	added, shown bool
	// taken: an open finding stands for it.
	taken bool
}

// noting has what the open findings are compared with.
type noting struct {
	options     engine.Options
	cmp         *comparison
	start       time.Time
	today, view string
	rules       *engine.RuleReader
	texts       map[string]*sourceText
	// states has what rule returns, by the rule and the file.
	states map[[2]string]string
	// commit and branch are what is checked out.
	commit, branch string
	// linted and untyped are the files, and the directories with one, that the run
	// read and could not analyze.
	linted, untyped map[string]bool
	indexed         bool
}

func hashOf(parts ...any) string {
	data, err := json.Marshal(parts)
	if err != nil {
		return outcomes.Hash(fmt.Sprint(parts...))
	}
	return outcomes.Hash(string(data))
}

func absoluteIn(dir, name string) string {
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(dir, name)
}

// moduleToNote is a module with findings that are open or shown.
type moduleToNote struct {
	dir, checkout string
	in            outcomes.Module
}

func modulesToNote(state string, now *engine.Result, shown []report.Issue) ([]moduleToNote, error) {
	news := map[string]bool{}
	for _, is := range shown {
		if module, _, ok := now.EntryOf(is); ok && !report.AboutGolyze(is.Linter, is.Rule) {
			news[module] = true
		}
	}
	var out []moduleToNote
	var errs []error
	for _, dir := range now.ModuleDirs {
		data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		in, err := outcomes.In(state, modfile.ModulePath(data))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if m := (moduleToNote{dir, real(dir), in}); news[dir] || in.HasOpen(m.checkout) {
			out = append(out, m)
		}
	}
	return out, errors.Join(errs...)
}

// openNow is an open finding with where its declaration is now.
type openNow struct {
	*outcomes.Open
	entry baseline.Entry
	place declPlace
	// line is where its line is now, or 0, and instead are the lines in its place.
	line    int
	instead []int
}

func (n *noting) settle(module string, found []*foundNow, open []outcomes.Open, c *outcomes.Changes) []outcomes.Open {
	byEntry := map[baseline.Entry][]*foundNow{}
	for _, f := range found {
		byEntry[f.entry] = append(byEntry[f.entry], f)
	}
	var still []outcomes.Open
	// take notes that an open finding is the one that the run found.
	take := func(o outcomes.Open, f *foundNow) {
		f.taken = true
		n.update(&o, module, f)
		still = append(still, o)
	}
	free := func(e baseline.Entry, file string, lines ...int) *foundNow {
		for _, f := range byEntry[e] {
			if !f.taken && f.file == file && slices.Contains(lines, f.line) {
				return f
			}
		}
		return nil
	}

	// In turn: on its own line, on the line that is there instead, and, when its
	// declaration was renamed or moved, on the same line of another.
	var left []*openNow
	for i := range open {
		o := &openNow{Open: &open[i]}
		var err error
		if o.entry, err = baseline.ParseEntry(o.Entry); err != nil {
			continue
		}
		file := filepath.Join(module, filepath.FromSlash(o.File))
		if f := free(o.entry, file, o.Line); f != nil {
			if t := n.text(file); t.err == nil && t.lines.Holds(*o.Open) {
				take(*o.Open, f)
				continue
			}
		}
		left = append(left, o)
	}
	rest := left
	left = nil
	for _, o := range rest {
		o.place = n.find(module, o.entry, o.File)
		if o.place.there {
			o.line, o.instead = o.place.text.lines.Find(*o.Open, o.place.from, o.place.to)
			if f := free(o.entry, o.place.file, o.line); f != nil {
				take(*o.Open, f)
				continue
			}
		}
		left = append(left, o)
	}
	rest, left = left, nil
	for _, o := range rest {
		var f *foundNow
		if o.place.there {
			f = free(o.entry, o.place.file, o.instead...)
		} else if !o.place.unknown && o.View == n.view && n.sameWork(o.Open) {
			for _, g := range found {
				if g.taken || g.entry.Rule != o.entry.Rule {
					continue
				}
				t := n.text(g.file)
				if t.err != nil {
					o.place.unknown = true
					continue
				}
				if !t.lines.Has(*o.Open, g.line) {
					continue
				}
				if g.added {
					f = g
					break
				}
				if !n.cmp.compared { // it can be new
					o.place.unknown = true
					continue
				}
				// Without a finding before the change, the declaration was renamed,
				// and the lines around tell whether it was this one. With one, it was
				// renamed before a merge, or is another one like it.
				like := t.lines.Like(*o.Open, g.line)
				had, err := n.cmp.had(module, g.entry)
				if like && !had && err == nil {
					f = g
				} else if like || !had || err != nil {
					o.place.unknown = true
				}
			}
		}
		if f != nil {
			take(*o.Open, f)
			continue
		}
		left = append(left, o)
	}

	for _, o := range left {
		how, looked := n.outcome(module, o)
		switch {
		case o.Expired(n.start):
		case !looked:
			still = append(still, *o.Open)
		case how == "": // its package does not type-check
			o.Seen = n.today
			still = append(still, *o.Open)
		default:
			c.End(o.entry.Rule, how, o.Runs)
		}
	}
	for _, f := range found {
		if f.shown && !f.taken {
			var o outcomes.Open
			if n.update(&o, module, f) {
				c.Add(f.entry.Rule)
				still = append(still, o)
			}
		}
	}
	slices.SortStableFunc(still, func(a, b outcomes.Open) int {
		if c := strings.Compare(a.File, b.File); c != 0 {
			return c
		}
		return a.Line - b.Line
	})
	return still
}

// update notes in an open finding that the run found it. It is false, and the
// finding as it was, when the file is not as the run read it.
func (n *noting) update(o *outcomes.Open, module string, f *foundNow) bool {
	file, err := filepath.Rel(module, f.file)
	t := n.text(f.file)
	if err != nil || !filepath.IsLocal(file) || t.err != nil {
		return false
	}
	rule, err := n.rule(f.entry.Rule, f.file)
	if err != nil {
		return false
	}
	entry := f.entry.String()
	if entry != o.Entry {
		if _, err := baseline.ParseEntry(entry); err != nil {
			return false // it could not be read back
		}
	}
	if !t.lines.Place(o, f.line) {
		return false
	}
	o.Entry, o.File = entry, filepath.ToSlash(file)
	o.Rule, o.View, o.Commit, o.Branch, o.Seen = rule, n.view, n.commit, n.branch, n.today
	if f.shown {
		o.Runs++
	}
	return true
}

// outcome returns how a finding ended that the run did not find. looked is false
// when the run cannot tell. No outcome is for one whose package the run could not
// analyze, which stays open.
func (n *noting) outcome(module string, o *openNow) (how outcomes.Outcome, looked bool) {
	now := n.cmp.now
	if len(now.Errors) > 0 || o.View != n.view || !n.cmp.whole(module) || !n.sameWork(o.Open) {
		return "", false
	}
	n.index()
	if n.untyped[filepath.Join(module, filepath.FromSlash(o.entry.Dir))] {
		return "", true
	}
	if o.place.unknown {
		return "", false
	}
	if !o.place.there {
		return outcomes.Removed, true
	}
	rule, err := n.rule(o.entry.Rule, o.place.file)
	if err != nil {
		return "", false
	}
	idle := slices.ContainsFunc(now.NotNeeded, func(r report.NotNeeded) bool {
		return r.Rule == o.entry.Rule && filepath.Dir(r.GoMod) == module
	})
	if idle || rule != o.Rule {
		return outcomes.RuleChanged, true
	}
	if !n.lints(module, o.place.file) {
		return "", false
	}
	lines := o.instead
	if o.line > 0 {
		lines = []int{o.line}
	}
	switch {
	case o.place.suppressed(o.entry.Rule, lines):
		return outcomes.Suppressed, true
	case o.line > 0:
		return outcomes.LineUnchanged, true
	case len(lines) == 0:
		return outcomes.Removed, true
	}
	return outcomes.Fixed, true
}

// sameWork reports whether what is checked out is the branch that had the finding.
// History cannot show it for another branch: changes without a commit are in a
// stash or came along, and both look the same.
func (n *noting) sameWork(o *outcomes.Open) bool {
	return o.Branch == n.branch && (o.Branch != "" || o.Commit == n.commit)
}

func (n *noting) index() {
	if n.indexed {
		return
	}
	n.indexed = true
	dirs := map[string]bool{}
	for _, in := range n.cmp.now.Packages {
		for _, dir := range in {
			dirs[dir] = true
		}
	}
	excluded := map[string]bool{}
	for _, f := range n.cmp.now.Excluded {
		excluded[f] = true
	}
	for _, f := range n.cmp.now.Files {
		if dirs[filepath.Dir(f)] && !excluded[f] {
			n.linted[f] = true
		}
	}
	for _, f := range n.cmp.now.Untyped {
		n.untyped[filepath.Dir(f)] = true
	}
}

// lints reports whether the run linted a file, which its build can leave out.
func (n *noting) lints(module, file string) bool {
	n.index()
	if filepath.Base(file) == "go.mod" {
		return len(n.cmp.now.Packages[module]) > 0
	}
	return n.linted[file]
}

// rule returns a hash of what a rule is for a file.
func (n *noting) rule(id, file string) (string, error) {
	key := [2]string{id, file}
	if h, ok := n.states[key]; ok {
		return h, nil
	}
	c, err := n.options.Configs.In(filepath.Dir(file))
	if err != nil {
		return "", err
	}
	s := n.rules.StateOf(n.options.Dir, c, id, file)
	n.states[key] = stateHash(s, c.LevelFor(id, file))
	return n.states[key], nil
}

func stateHash(s engine.RuleState, level config.Level) string {
	return hashOf(s.Off, level, s.Detects, s.Options)
}

// sourceText is a file as the run read it.
type sourceText struct {
	lines outcomes.Text
	src   []byte
	err   error
	// decls and comments are nil when the file is no Go file or does not parse.
	parsed   bool
	decls    *baseline.Decls
	comments []*suppress.Comment
}

func (n *noting) text(file string) *sourceText {
	t, ok := n.texts[file]
	if !ok {
		t = &sourceText{}
		if fi, err := os.Stat(file); err != nil {
			t.err = err
		} else if fi.ModTime().After(n.start) {
			t.err = fmt.Errorf("%s changed during the run", file)
		} else if t.src, t.err = os.ReadFile(file); t.err == nil {
			t.lines = outcomes.NewText(t.src)
		}
		n.texts[file] = t
	}
	return t
}

func (t *sourceText) parse(file string) {
	if t.parsed || t.err != nil {
		return
	}
	t.parsed = true
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, t.src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return
	}
	t.decls, t.comments = baseline.DeclsOf(fset, f, file), suppress.Parse(fset, f)
}

// declPlace is where a declaration is now.
type declPlace struct {
	there bool
	// unknown: a file that can have it could not be read.
	unknown  bool
	file     string
	text     *sourceText
	from, to int
}

// suppressed reports whether a comment covers a rule on one of the lines.
func (p declPlace) suppressed(rule string, lines []int) bool {
	return slices.ContainsFunc(p.text.comments, func(c *suppress.Comment) bool {
		return len(c.Problems) == 0 && slices.ContainsFunc(c.Rules, func(r suppress.Rule) bool { return r.ID == rule }) &&
			slices.ContainsFunc(lines, c.Covers)
	})
}

// find looks for the declaration of an entry in its package, first in the file
// that had it, then in those that the run linted: files of other builds can declare
// the same name.
func (n *noting) find(module string, e baseline.Entry, was string) declPlace {
	n.index()
	dir := filepath.Join(module, filepath.FromSlash(e.Dir))
	files := []string{filepath.Join(module, filepath.FromSlash(was))}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return declPlace{unknown: true}
	}
	var others []string
	for _, entry := range entries {
		switch file := filepath.Join(dir, entry.Name()); {
		case path.Ext(entry.Name()) != ".go" || strings.HasPrefix(entry.Name(), "_") || strings.HasPrefix(entry.Name(), ".") || file == files[0]:
		case n.linted[file]:
			files = append(files, file)
		default:
			others = append(others, file)
		}
	}
	unknown := false
	for _, file := range append(files, others...) {
		t := n.text(file)
		if errors.Is(t.err, os.ErrNotExist) {
			continue
		}
		p := declPlace{there: true, file: file, text: t}
		if t.err == nil && filepath.Ext(file) != ".go" {
			p.from, p.to = 1, t.lines.Len()
			return p
		}
		t.parse(file)
		if t.decls == nil {
			unknown = true
			continue
		}
		var ok bool
		if p.from, p.to, ok = t.decls.Lines(e.Decl, t.lines.Len()); ok && t.decls.Test == e.Test {
			return p
		}
	}
	return declPlace{unknown: unknown}
}
