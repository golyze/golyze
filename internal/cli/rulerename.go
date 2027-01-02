package cli

import (
	"bytes"
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/detects"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/fix"
	"github.com/golyze/golyze/internal/lazyregexp"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/outcomes"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/rename"
)

var ruleRenameCommand = command{
	name:    "rule rename",
	usage:   "golyze rule rename <old> <new> [--config FILE]",
	about:   "Give a rule of the repository another ID",
	minArgs: 2,
	maxArgs: 2,
	setup:   setupRuleRename,
}

// setupRuleRename is `golyze rule rename`: it gives a rule of the repository another
// ID wherever the repository names it.
func setupRuleRename(fs *flag.FlagSet) runFunc {
	cfgPath := fs.String("config", "", "find the rule with this configuration")
	return func(inv invocation) int {
		fail := func(err error) int {
			printError(inv.stderr, err)
			return 2
		}
		dir, err := os.Getwd()
		if err != nil {
			return fail(err)
		}
		r, err := newRenamer(inv.args[0], inv.args[1], dir, inv.stderr)
		if err != nil {
			return fail(err)
		}
		if err := r.plan(*cfgPath); err != nil {
			return fail(err)
		}
		files, err := r.write()
		if err != nil {
			return fail(fmt.Errorf("no rule was renamed: %w", err))
		}
		if err := r.renameOutcomes(); err != nil {
			fmt.Fprintf(inv.stderr, "golyze: the next golyze run --new counts the open findings of %s as new: %s\n", r.new, printableLines(err.Error(), "  "))
		}
		fmt.Fprintf(inv.stdout, "renamed %s to %s in %s\n", r.old, r.new, count(len(files), "file"))
		for _, f := range files {
			fmt.Fprintln(inv.stdout, escape.Text(r.rel(f)))
		}
		if n := len(r.uncounted); n > 0 {
			verb := "do"
			if n == 1 {
				verb = "does"
			}
			fmt.Fprintf(inv.stderr, "golyze: %s of %s %s not count, since the source of the rules differs from what was judged in more than the string after Name:\n", count(n, "judgment"), r.new, verb)
			for _, f := range r.uncounted {
				fmt.Fprintln(inv.stderr, escape.Text(r.rel(f)))
			}
		}
		return 0
	}
}

// write writes all files, or changes nothing. It returns their names in order.
func (r *renamer) write() ([]string, error) {
	var files []fix.File
	var names []string
	for _, u := range r.records {
		files = append(files, u.Files()...)
		names = append(names, u.Paths()...)
	}
	for _, f := range sortedEdits(r.edits) {
		files = append(files, f)
		names = append(names, f.Name)
	}
	defer holdSignals()()
	if err := fix.WriteAll(fix.Batch{Top: r.top, Files: files}); err != nil {
		return nil, err
	}
	for _, u := range r.records {
		u.Clean()
	}
	slices.Sort(names)
	return names, nil
}

// sortedEdits returns the files by name.
func sortedEdits(edits map[string]fix.File) []fix.File {
	return slices.SortedFunc(maps.Values(edits), func(a, b fix.File) int { return strings.Compare(a.Name, b.Name) })
}

// ruleName is what a new name can have: it is written without quotes into comments,
// .golyze.yaml and commands.
var ruleName = lazyregexp.New(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

const local = "local/"

// renamer finds what a rename changes. Its paths have no symbolic links in the
// directory that it was started in.
type renamer struct {
	old, new string // IDs
	ids      rename.IDs
	dir, top string
	stderr   io.Writer
	tree     *rename.Tree
	lookup   *config.Lookup
	// home is the .golyze/rules directory that has the rule, whose analyzer has the
	// new name already.
	home string
	// seeing are the configurations that see the rule, and others the rest.
	seeing, others []*config.Config
	names          map[string][]string // of the Go rules in a directory
	edits          map[string]fix.File
	records        []*baseline.Update
	// uncounted are the judgments of the rule that do not count under its new ID.
	uncounted []string
	// before and after are the hashes of the Go rules with the old and the new name.
	before, after string
	// done: a configuration has the new ID, as after a merge with a branch from before
	// the rename, and what is left of the old ID joins it.
	done bool
	// named tells that something besides the rule had the old ID.
	named bool
	// everywhere tells that the configuration came from --config, which applies to
	// every file.
	everywhere bool
}

func newRenamer(old, id, dir string, stderr io.Writer) (*renamer, error) {
	for _, id := range []string{old, id} {
		if !strings.HasPrefix(id, local) {
			return nil, fmt.Errorf("%s is no rule of this repository, whose IDs start with local/, and only those can be renamed", id)
		}
	}
	switch name := strings.TrimPrefix(id, local); {
	case !ruleName.Get().MatchString(name):
		return nil, fmt.Errorf("%s cannot be the new ID: after local/ it can have letters, digits, _, . and -", id)
	case old == id:
		return nil, errors.New("both IDs are the same")
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	top, err := rename.Top(real)
	if err != nil {
		return nil, err
	}
	return &renamer{
		old: old, new: id, ids: rename.IDs{old: id}, dir: real, top: top, stderr: stderr,
		lookup: config.Nearest(engine.Presets), names: map[string][]string{}, edits: map[string]fix.File{},
	}, nil
}

func (r *renamer) rel(path string) string { return relativeTo(r.dir)(path) }

// plan finds every change, or why the rule cannot be renamed.
func (r *renamer) plan(cfgPath string) error {
	c, err := r.start(cfgPath)
	if err != nil {
		return err
	}
	if err := r.findRule(c); err != nil {
		return err
	}
	if err := r.checkedOut(); err != nil {
		return err
	}
	if r.tree, err = rename.Walk(r.top); err != nil {
		return err
	}
	if err := r.findConfigs(c); err != nil {
		return err
	}
	if err := r.newIsFree(); err != nil {
		return err
	}
	if err := r.editConfigs(); err != nil {
		return err
	}
	if err := r.editComments(); err != nil {
		return err
	}
	if err := r.editJudgments(); err != nil {
		return err
	}
	return r.editRecords()
}

// checkedOut returns an error when the working tree leaves out a file with the old ID, as
// in a sparse checkout: the rename would not reach it, and say nothing.
func (r *renamer) checkedOut() error {
	if !changed.MayLeaveOut(r.top) {
		return nil
	}
	repo, err := changed.OpenForBase(r.top)
	if err != nil {
		return err
	}
	files, err := repo.LeftOutNaming(r.old)
	if err != nil {
		return err
	}
	files = slices.DeleteFunc(files, func(name string) bool {
		return !rename.Within(r.top, filepath.Join(r.top, filepath.FromSlash(name)))
	})
	if len(files) == 0 {
		return nil
	}
	var dirs []string
	for _, name := range files {
		dir := path.Dir(name)
		if at := strings.Index("/"+dir+"/", "/.golyze/"); at >= 0 {
			dir = dir[:at+len(".golyze")]
		}
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	git := escape.NewCommand("git")
	if at := r.rel(r.top); at != "." {
		git = git.Flag("-C", at)
	}
	if dirs = slices.Compact(dirs); len(dirs) > 3 || slices.Contains(dirs, ".") {
		git = git.Words("sparse-checkout", "disable")
	} else {
		git = git.Words("sparse-checkout", "add").Paths(dirs...)
	}
	what := escape.Text(r.rel(filepath.Join(r.top, filepath.FromSlash(files[0]))))
	if n := len(files) - 1; n > 0 {
		what += fmt.Sprintf(" and %d more", n)
	}
	return fmt.Errorf("git has %s, which the working tree leaves out, as in a sparse checkout, so the rename would leave %s there: run %s", what, r.old, git)
}

// start returns the configuration of the directory that golyze runs in.
func (r *renamer) start(path string) (*config.Config, error) {
	if path == "" {
		c, err := r.lookup.In(r.dir)
		if err == nil && c.Path == "" {
			err = errors.New("there is no .golyze.yaml here or above, so no rule of the repository")
		}
		return c, err
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(r.dir, path)
	}
	r.everywhere = true
	return config.Load(pathname.RealParent(path), engine.Presets)
}

// goNames returns the names of the Go rules in a directory.
func (r *renamer) goNames(dir string) ([]string, error) {
	if !load.IsModuleRoot(dir) {
		return nil, nil
	}
	if names, ok := r.names[dir]; ok {
		return names, nil
	}
	names, err := goRuleNames([]string{dir}, r.stderr)
	if err != nil {
		return nil, err
	}
	r.names[dir] = names
	return names, nil
}

// defines reports whether a directory of rules has one with an ID.
func (r *renamer) defines(dir, id string) (bool, error) {
	names, err := r.goNames(dir)
	return slices.Contains(names, strings.TrimPrefix(id, local)), err
}

// findRule finds the directory with the rule.
func (r *renamer) findRule(c *config.Config) error {
	old, id := strings.TrimPrefix(r.old, local), strings.TrimPrefix(r.new, local)
	var mods []string
	for _, dir := range c.RuleDirs {
		// Otherwise it would look as if it had no rules.
		if _, err := os.ReadDir(dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if load.IsModuleRoot(dir) {
			mods = append(mods, dir)
		}
	}
	if len(mods) == 0 {
		return fmt.Errorf("there is no rule %s here: no directory of rules has a Go module", r.old)
	}
	for _, dir := range mods {
		names, err := r.goNames(dir)
		if err != nil {
			return err
		}
		if slices.Contains(names, old) {
			if possible := engine.AnalyzerName(id); possible != id {
				return fmt.Errorf("%s cannot be the Name of an analyzer, which has to be a Go identifier, such as %s", id, cmp.Or(possible, "noexit"))
			}
			return fmt.Errorf("an analyzer in %s still has the name %s: change its Name to %s first, or update the module that has the analyzer, and golyze does the rest", r.rel(dir), old, id)
		}
		if at := slices.Index(names, id); at >= 0 && slices.Contains(names[at+1:], id) {
			return fmt.Errorf("two analyzers in %s have the name %s", r.rel(dir), id)
		}
		if r.home == "" && slices.Contains(names, id) {
			r.home = dir
		}
	}
	if r.home == "" {
		return fmt.Errorf("no analyzer in the directories of rules here has the name %s: change the Name of the analyzer first, or update the module that has it", id)
	}
	if !rename.Within(r.top, r.home) {
		return fmt.Errorf("the rule is in %s, outside this repository or in a copy of another one", r.home)
	}
	return nil
}

func (r *renamer) sees(c *config.Config) bool {
	return slices.ContainsFunc(c.RuleDirs, func(dir string) bool { return pathname.Same(dir, r.home) })
}

// owner tells whose a rule with an ID is for a configuration.
type owner int

const (
	nobodys owner = iota // no directory of rules that it sees has the ID
	ours                 // the rule to rename
	theirs               // another rule with the same ID
)

func (r *renamer) ownerOf(c *config.Config, id string) (owner, error) {
	if r.sees(c) {
		return ours, nil
	}
	for _, dir := range c.RuleDirs {
		if has, err := r.defines(dir, id); has || err != nil {
			return theirs, err
		}
	}
	return nobodys, nil
}

// findConfigs reads the configurations of the repository: every .golyze.yaml, and,
// since --config and `extends` take any name, the files that are written like one.
func (r *renamer) findConfigs(start *config.Config) error {
	add := func(c *config.Config) {
		if r.sees(c) {
			r.seeing = append(r.seeing, c)
		} else {
			r.others = append(r.others, c)
		}
	}
	add(start)
	for _, path := range slices.Concat(r.tree.YAML, r.tree.Links, r.tree.Other) {
		if path == start.Path || strings.HasSuffix(path, ".go") {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			if filepath.Base(path) == config.FileName {
				return err
			}
			continue
		}
		named := bytes.Contains(data, []byte(r.old)) || bytes.Contains(data, []byte(r.new))
		if filepath.Base(path) != config.FileName {
			if !named && !bytes.Contains(data, []byte("extends")) {
				continue
			}
			ids, err := rename.InConfig(data)
			named = err == nil && slices.ContainsFunc(ids, func(n rename.Named) bool { return n.ID == r.old || n.ID == r.new })
		}
		c, err := r.lookup.File(path)
		if err == nil {
			add(c)
		} else if named {
			return err
		}
	}
	return nil
}

// newIsFree returns an error when a configuration that sees the rule has something
// with the new ID already.
func (r *renamer) newIsFree() error {
	for _, c := range r.seeing {
		for _, dir := range c.RuleDirs {
			here := pathname.Same(dir, r.home)
			if !here {
				if has, err := r.defines(dir, r.old); err != nil {
					return err
				} else if has {
					return fmt.Errorf("%s sees two rules with the ID %s, in %s and %s", r.rel(c.Path), r.old, r.rel(r.home), r.rel(dir))
				}
			}
			if here {
				continue
			}
			if has, err := r.defines(dir, r.new); err != nil {
				return err
			} else if has {
				return fmt.Errorf("there is a rule %s already: an analyzer in %s", r.new, r.rel(dir))
			}
		}
	}
	return nil
}

// at is real with the spelling of an edit of the same file: `extends` can have
// another case than the directory, where the file system ignores it.
func (r *renamer) at(path string) string { return spelledIn(r.edits, path) }

func spelledIn(edits map[string]fix.File, path string) string {
	path = pathname.Real(path)
	for _, name := range slices.Sorted(maps.Keys(edits)) {
		if name != path && strings.EqualFold(name, path) && pathname.Same(name, path) {
			return name
		}
	}
	return path
}

// edit notes the new text of a file.
func (r *renamer) edit(path string, before, after []byte) error {
	if !rename.Within(r.top, path) {
		return fmt.Errorf("%s has %s and is outside this repository or in a copy of another one", path, r.old)
	}
	r.edits[path] = fix.File{Name: path, Before: before, After: after}
	return nil
}

func (r *renamer) editConfigs() error {
	if err := r.findDone(); err != nil {
		return err
	}
	for _, c := range r.seeing {
		for _, path := range c.Files {
			path = r.at(path)
			if _, ok := r.edits[path]; ok {
				continue
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			after, err := rename.Config(data, r.ids)
			if err != nil {
				return fmt.Errorf("%s: %w", r.rel(path), err)
			}
			if bytes.Equal(data, after) {
				continue
			}
			r.named = true
			if err := r.edit(path, data, after); err != nil {
				return err
			}
		}
	}
	for _, c := range r.others {
		for _, path := range c.Files {
			if _, ok := r.edits[r.at(path)]; !ok {
				continue
			}
			if whose, err := r.ownerOf(c, r.old); err != nil {
				return err
			} else if whose == theirs {
				return fmt.Errorf("%s names %s for %s too, which has another rule with this ID: write the ID into the configurations instead of the file that they share", r.rel(path), r.old, r.rel(c.Path))
			}
		}
	}
	return nil
}

// findDone finds out whether the rename was done before. A file with both IDs does not
// tell which entry is right.
func (r *renamer) findDone() error {
	for _, c := range r.seeing {
		for _, path := range c.Files {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			names, err := rename.InConfig(data)
			if err != nil {
				return fmt.Errorf("%s: %w", r.rel(path), err)
			}
			has := func(id string) int { return slices.IndexFunc(names, func(n rename.Named) bool { return n.ID == id }) }
			at := has(r.new)
			if at >= 0 && has(r.old) >= 0 {
				return fmt.Errorf("%s:%d has %s already, beside %s: leave one of the entries, with %[3]s", r.rel(path), names[at].Line, r.new, r.old)
			}
			r.done = r.done || at >= 0
		}
	}
	return nil
}

// ownerIn tells whose a rule with an ID is for the files in a directory. An ID that
// their .golyze.yaml does not know can only be for a run with --config.
func (r *renamer) ownerIn(dir, id string) (owner, error) {
	path := r.lookup.Path(dir)
	if path != "" {
		c, err := r.lookup.File(path)
		if err != nil {
			return nobodys, err
		}
		if whose, err := r.ownerOf(c, id); whose != nobodys || err != nil {
			return whose, err
		}
		// What is left of a rule that is gone would join that other rule.
		if whose, err := r.ownerOf(c, r.new); whose == theirs || err != nil {
			return nobodys, err
		}
	}
	if r.everywhere || slices.ContainsFunc(r.seeing, func(c *config.Config) bool { return filepath.Base(c.Path) != config.FileName }) {
		return ours, nil
	}
	return nobodys, nil
}

func (r *renamer) editComments() error {
	for _, path := range slices.Concat(r.tree.Go, r.tree.Links) {
		if !strings.HasSuffix(path, ".go") {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, n := range rename.InComments(data) {
			if n.ID != r.old && n.ID != r.new {
				continue
			}
			whose, err := r.ownerIn(filepath.Dir(path), n.ID)
			switch {
			case err != nil:
				return err
			case whose != ours:
			case n.ID == r.new && r.done:
			case n.ID == r.new:
				return fmt.Errorf("%s:%d has %s already, which golyze writes there itself: put %s back", r.rel(path), n.Line, r.new, r.old)
			default:
				r.named = true
				if err := r.edit(path, data, rename.Comments(data, r.ids)); err != nil {
					return err
				}
			}
		}
	}
	for _, link := range r.tree.Links {
		if _, ok := r.edits[link]; !ok {
			continue
		}
		delete(r.edits, link)
		if _, ok := r.edits[r.at(link)]; !ok {
			return fmt.Errorf("%s has %s and is a symbolic link, which golyze does not write through", r.rel(link), r.old)
		}
	}
	return nil
}

// editJudgments gives the judgments of the rule its new ID. Those that were made
// of the rules as they are but for the Name get the new hash and go on counting.
// The Go rules beside it share one hash, so those of the others get it too.
func (r *renamer) editJudgments() error {
	if load.IsModuleRoot(r.home) {
		r.before = r.goRulesBefore()
		r.after = detects.ReadGoModuleAs(r.home, func(path string, data []byte) []byte {
			if f, ok := r.edits[pathname.Real(path)]; ok {
				return f.After
			}
			return data
		}).Hash
	}
	for _, path := range r.tree.Judgments {
		j, err := baseline.ReadJudgment(path)
		if err != nil {
			return fmt.Errorf("%s: %w", r.rel(path), err)
		}
		rehashed := r.before != r.after && j.Detects == r.before
		if j.Rule != r.old && !rehashed {
			// ownerIn can fail on a configuration that nothing here depends on.
			continue
		}
		entry, err := baseline.ParseEntry(j.Entry)
		if err != nil {
			return err
		}
		module := filepath.Dir(filepath.Dir(filepath.Dir(path)))
		// Another module can have the same source, and so the same hash.
		whose, err := r.ownerIn(filepath.Join(module, filepath.FromSlash(entry.Dir)), r.old)
		if err != nil {
			return err
		}
		if whose != ours {
			continue
		}
		if rehashed {
			j.Detects = r.after
			r.named = r.named || r.done
		}
		if j.Rule == r.old {
			if j.Detects != r.after {
				r.uncounted = append(r.uncounted, path)
			}
			entry.Rule, j.Rule = r.new, r.new
			j.Entry, r.named = entry.String(), true
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text, err := j.Format()
		if err != nil {
			return fmt.Errorf("%s: %w", r.rel(path), err)
		}
		if err := r.edit(path, data, text); err != nil {
			return err
		}
	}
	return nil
}

// renameOutcomes has the findings that are open on this machine in this checkout go
// on under the new ID, once the files are written.
func (r *renamer) renameOutcomes() error {
	state := outcomes.DefaultDir()
	if state == "" {
		return nil // golyze run notes none then
	}
	var modules []string
	for _, path := range r.tree.Other {
		if filepath.Base(path) == "go.mod" {
			modules = append(modules, filepath.Dir(path))
		}
	}
	var errs []error
	for _, dir := range modules {
		data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		in, err := outcomes.In(state, modfile.ModulePath(data))
		if err != nil || !in.HasOpen(dir) {
			continue // golyze run notes nothing for such a path
		}
		errs = append(errs, in.Update(dir, func(open []outcomes.Open, _ *outcomes.Changes) []outcomes.Open {
			for i := range open {
				r.renameOutcome(dir, &open[i])
			}
			return open
		}))
	}
	return errors.Join(errs...)
}

// renameOutcome renames the rule of an open finding of the module in dir, if it is
// this one, and has a rename not count as a change of any rule beside it.
func (r *renamer) renameOutcome(dir string, o *outcomes.Open) {
	entry, err := baseline.ParseEntry(o.Entry)
	if err != nil || !strings.HasPrefix(entry.Rule, local) {
		return
	}
	file := filepath.Join(dir, filepath.FromSlash(o.File))
	// The files have the new ID by now, and lookup what it read before.
	if whose, err := r.ownerIn(filepath.Dir(file), r.old); err != nil || whose != ours {
		return
	}
	if c, err := r.lookup.In(filepath.Dir(file)); err == nil {
		s, level := engine.ConfiguredState(c, entry.Rule, file), c.LevelFor(entry.Rule, file)
		if !s.Off {
			s.Detects = r.before
			if o.Rule == stateHash(s, level) {
				s.Detects = r.after
				o.Rule = stateHash(s, level)
			}
		}
	}
	if entry.Rule == r.old {
		entry.Rule = r.new
		o.Entry = entry.String()
	}
}

// editRecords gives the recorded violations of the rule its new ID.
func (r *renamer) editRecords() error {
	for _, dir := range r.tree.Records {
		record, err := baseline.Load(dir)
		if err != nil {
			return err
		}
		mine := map[string]bool{} // the package directories where the rule is the renamed one
		for _, e := range slices.SortedFunc(maps.Keys(record.Violations), baseline.Entry.Compare) {
			if e.Rule != r.old && e.Rule != r.new {
				continue
			}
			whose, err := r.ownerIn(filepath.Join(dir, filepath.FromSlash(e.Dir)), e.Rule)
			switch {
			case err != nil:
				return err
			case e.Rule == r.new && whose != theirs && r.done:
			case e.Rule == r.new && whose != theirs:
				return fmt.Errorf("the baseline in %s has %s already, from another rule: choose another ID", r.rel(filepath.Join(dir, ".golyze")), r.new)
			case e.Rule == r.old && whose == ours:
				mine[e.Dir] = true
			}
		}
		if len(mine) == 0 {
			continue
		}
		r.named = true
		now := baseline.Counts{}
		for e, n := range record.Violations {
			if e.Rule == r.old && mine[e.Dir] {
				e.Rule = r.new
			}
			// Two branches can have recorded the same violations, under both IDs.
			now[e] = max(now[e], n)
		}
		update, err := record.With(now)
		if err != nil {
			return err
		}
		r.records = append(r.records, update)
	}
	if !r.named {
		return fmt.Errorf("no configuration, comment, baseline or judgment here names %s, so there is nothing to rename", r.old)
	}
	return nil
}

// goRulesBefore returns the hash of the Go rules with the old name put back.
func (r *renamer) goRulesBefore() string {
	return detects.ReadGoModuleAs(r.home, func(_ string, data []byte) []byte {
		if r.done {
			data = rename.Comments(data, rename.IDs{r.new: r.old})
		}
		return rename.Analyzer(data, strings.TrimPrefix(r.new, local), strings.TrimPrefix(r.old, local))
	}).Hash
}
