package cli

import (
	"bytes"
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/detects"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/fix"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pattern"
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
// ID wherever the repository names it, and tells the baselines.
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
		files, err := writeEdits(r.top, r.edits, r.moves)
		if err != nil {
			return fail(fmt.Errorf("no rule was renamed: %w", err))
		}
		fmt.Fprintf(inv.stdout, "renamed %s to %s in %s\n", r.old, r.new, count(len(files)+len(r.moves), "file"))
		for _, m := range r.moves {
			fmt.Fprintf(inv.stdout, "%s -> %s\n", printable(r.rel(m.From)), printable(r.rel(m.To)))
		}
		for _, f := range files {
			fmt.Fprintln(inv.stdout, printable(r.rel(f.Name)))
		}
		return 0
	}
}

// writeEdits writes all files below top and moves others, or changes nothing. It
// returns the files in their order.
func writeEdits(top string, edits map[string]fix.File, moves []fix.Move) ([]fix.File, error) {
	// An interrupt would leave half of it.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(interrupts)
	files := slices.Collect(maps.Values(edits))
	slices.SortFunc(files, func(a, b fix.File) int { return strings.Compare(a.Name, b.Name) })
	return files, fix.WriteAll(top, files, moves)
}

// ruleName is what a new name can have: it is written without quotes into comments,
// golyze.yaml and commands.
var ruleName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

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
	// home is the .golyze/rules directory that has the rule, and goRule tells
	// that it is an analyzer there, which has the new name already.
	home   string
	goRule bool
	// seeing are the configurations that see the rule, and others the rest.
	seeing, others []*config.Config
	names          map[string][]string // of the Go rules in a directory
	edits          map[string]fix.File
	moves          []fix.Move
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
	case !ruleName.MatchString(name) || strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml"):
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

// start returns the configuration of the directory that golyze runs in.
func (r *renamer) start(path string) (*config.Config, error) {
	if path == "" {
		c, err := r.lookup.In(r.dir)
		if err == nil && c.Path == "" {
			err = errors.New("there is no golyze.yaml here or above, so no rule of the repository")
		}
		return c, err
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(r.dir, path)
	}
	r.everywhere = true
	return config.Load(config.RealPath(path), engine.Presets)
}

// hasPattern reports whether a directory has a pattern rule, by its exact name on a
// file system that ignores case too.
func hasPattern(dir, id string) (bool, error) {
	files, err := pattern.List([]string{dir})
	return slices.Contains(files, filepath.Join(dir, strings.TrimPrefix(id, local)+".yaml")), err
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
	if has, err := hasPattern(dir, id); has || err != nil {
		return has, err
	}
	names, err := r.goNames(dir)
	return slices.Contains(names, strings.TrimPrefix(id, local)), err
}

// findRule finds the directory with the rule.
func (r *renamer) findRule(c *config.Config) error {
	old, id := strings.TrimPrefix(r.old, local), strings.TrimPrefix(r.new, local)
	var mods []string
	for _, dir := range c.RuleDirs {
		if has, err := hasPattern(dir, r.old); err != nil {
			return err
		} else if has {
			r.home = dir
			break
		}
		if load.IsModuleRoot(dir) {
			mods = append(mods, dir)
		}
	}
	if r.home == "" {
		if len(mods) == 0 {
			return fmt.Errorf("there is no rule %s here: no directory of rules has the file %s.yaml", r.old, old)
		}
		for _, dir := range mods {
			names, err := r.goNames(dir)
			if err != nil {
				return err
			}
			if slices.Contains(names, old) {
				if possible := engine.AnalyzerName(id); possible != id {
					return fmt.Errorf("%s is a Go rule, and %s cannot be the Name of its analyzer, which has to be a Go identifier, such as %s", r.old, id, cmp.Or(possible, "noexit"))
				}
				return fmt.Errorf("an analyzer in %s still has the name %s: change its Name to %s first, and golyze does the rest", r.rel(dir), old, id)
			}
			if at := slices.Index(names, id); at >= 0 && slices.Contains(names[at+1:], id) {
				return fmt.Errorf("two analyzers in %s have the name %s", r.rel(dir), id)
			}
			if r.home == "" && slices.Contains(names, id) {
				r.home, r.goRule = dir, true
			}
		}
		if r.home == "" && engine.AnalyzerName(id) != id {
			return fmt.Errorf("there is no file %s.yaml in the directories of rules here, and %s cannot be the name of a Go rule, which has to be a Go identifier", old, id)
		}
		if r.home == "" {
			return fmt.Errorf("there is no file %s.yaml in the directories of rules here, and no analyzer with the name %s: for a Go rule, change the Name of the analyzer first", old, id)
		}
	}
	if !rename.Within(r.top, r.home) {
		return fmt.Errorf("the rule is in %s, outside this repository or in a copy of another one", r.home)
	}
	if r.goRule {
		return nil
	}
	from := filepath.Join(r.home, old+".yaml")
	text, err := os.ReadFile(from)
	r.moves = []fix.Move{{From: from, To: filepath.Join(r.home, id+".yaml"), Text: text}}
	return err
}

func (r *renamer) sees(c *config.Config) bool {
	return slices.ContainsFunc(c.RuleDirs, func(dir string) bool { return sameFile(dir, r.home) })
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

// findConfigs reads the configurations of the repository: every golyze.yaml, and,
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
			here := sameFile(dir, r.home)
			if !here {
				if has, err := r.defines(dir, r.old); err != nil {
					return err
				} else if has {
					return fmt.Errorf("%s sees two rules with the ID %s, in %s and %s", r.rel(c.Path), r.old, r.rel(r.home), r.rel(dir))
				}
			}
			if has, err := hasPattern(dir, r.new); err != nil {
				return err
			} else if has {
				return fmt.Errorf("there is a rule %s already: %s", r.new, r.rel(filepath.Join(dir, strings.TrimPrefix(r.new, local)+".yaml")))
			}
			if here && r.goRule {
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

// real returns the file that a path leads to.
func real(path string) string {
	if to, err := filepath.EvalSymlinks(path); err == nil {
		return to
	}
	return path
}

// at is real with the spelling of an edit of the same file: `extends` can have
// another case than the directory, where the file system ignores it.
func (r *renamer) at(path string) string { return spelledIn(r.edits, path) }

func spelledIn(edits map[string]fix.File, path string) string {
	path = real(path)
	for name := range edits {
		if name != path && strings.EqualFold(name, path) && sameFile(name, path) {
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
			names, err := rename.InConfig(data)
			if err != nil {
				return fmt.Errorf("%s: %w", r.rel(path), err)
			}
			for _, n := range names {
				if n.ID == r.new {
					return fmt.Errorf("%s:%d has %s already, which golyze writes there itself: put %s back", r.rel(path), n.Line, r.new, r.old)
				}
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

// ownerIn tells whose a rule with an ID is for the files in a directory. An ID that
// their golyze.yaml does not know can only be for a run with --config.
func (r *renamer) ownerIn(dir, id string) (owner, string, error) {
	path := r.lookup.Path(dir)
	if path != "" {
		c, err := r.lookup.File(path)
		if err != nil {
			return nobodys, path, err
		}
		if whose, err := r.ownerOf(c, id); whose != nobodys || err != nil {
			return whose, path, err
		}
		// What is left of a rule that is gone would join that other rule.
		if whose, err := r.ownerOf(c, r.new); whose == theirs || err != nil {
			return nobodys, path, err
		}
	}
	if r.everywhere || slices.ContainsFunc(r.seeing, func(c *config.Config) bool { return filepath.Base(c.Path) != config.FileName }) {
		return ours, path, nil
	}
	return nobodys, path, nil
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
			whose, _, err := r.ownerIn(filepath.Dir(path), n.ID)
			switch {
			case err != nil:
				return err
			case whose != ours:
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

// editJudgments gives the judgments of the rule its new ID: what it detects is the
// same, so they go on counting. The Go rules beside it share one hash, which the
// rename changes with the source, so those of the others get the new one too.
func (r *renamer) editJudgments() error {
	var before, after string
	if load.IsModuleRoot(r.home) {
		if r.goRule {
			before = r.goRulesBefore()
		} else {
			before = detects.ReadGoModule(r.home).Hash
		}
		after = detects.ReadGoModuleAs(r.home, func(path string, data []byte) []byte {
			if f, ok := r.edits[real(path)]; ok {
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
		rehashed := before != after && j.Detects == before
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
		whose, _, err := r.ownerIn(filepath.Join(module, filepath.FromSlash(entry.Dir)), r.old)
		if err != nil {
			return err
		}
		if whose != ours {
			continue
		}
		if rehashed {
			j.Detects = after
		}
		if j.Rule == r.old {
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

// ownerOfMention tells whose a rule is that a record names, and which configuration
// says so, "" when there is none. It is nobody's when that configuration is gone.
func (r *renamer) ownerOfMention(dir string, record *baseline.Record, m baseline.Mention, id string) (owner, string, error) {
	name := func(path string) string {
		if rel, err := filepath.Rel(dir, path); err == nil && config.Exists(path) {
			return filepath.ToSlash(rel)
		}
		return ""
	}
	switch {
	case m.Dir != "":
		whose, path, err := r.ownerIn(filepath.Join(dir, filepath.FromSlash(m.Dir)), id)
		file := name(path)
		// The configuration had a rule of its own that is gone.
		if whose == ours && file != "" && !slices.ContainsFunc(r.seeing, func(c *config.Config) bool { return c.Path == path }) && slices.Contains(record.Mentions(id), baseline.Mention{File: file}) {
			whose = nobodys
		}
		return whose, file, err
	case m.File != "":
		path := filepath.Join(dir, filepath.FromSlash(m.File))
		if !config.Exists(path) {
			return nobodys, m.File, nil
		}
		c, err := r.lookup.File(path)
		if err != nil {
			return nobodys, m.File, err
		}
		whose, err := r.ownerOf(c, id)
		return whose, m.File, err
	}
	rules, file := filepath.Join(dir, ".golyze", "rules"), r.beside(dir)
	if sameFile(rules, r.home) {
		return ours, file, nil
	}
	has, err := r.defines(rules, id)
	if has {
		return theirs, file, err
	}
	return nobodys, file, err
}

// beside returns the name of the configuration in a directory, for the rules there,
// or "". It can have any name when others extend it, and need not name a rule.
func (r *renamer) beside(dir string) string {
	if config.Exists(filepath.Join(dir, config.FileName)) {
		return config.FileName
	}
	for _, c := range slices.Concat(r.seeing, r.others) {
		for _, path := range c.Files {
			if sameFile(filepath.Dir(path), dir) {
				return filepath.Base(path)
			}
		}
	}
	return ""
}

func (r *renamer) editRecords() error {
	records, renames := map[string]*baseline.Record{}, map[string]baseline.Renames{}
	for _, dir := range r.tree.Records {
		record, err := baseline.Load(dir)
		if err != nil {
			return err
		}
		if renames[dir], err = r.renamesFor(dir, record); err != nil {
			return err
		}
		records[dir] = record
	}
	if !r.named && r.goRule {
		return fmt.Errorf("no configuration, comment or baseline here names %s, so there is nothing to rename", r.old)
	}
	for _, dir := range r.tree.Records {
		rules, err := r.goRulesFor(dir, records[dir])
		if err != nil {
			return err
		}
		if len(renames[dir])+len(rules) == 0 {
			continue
		}
		path, data, err := records[dir].ApproveRenames(renames[dir], rules)
		if err != nil {
			return err
		}
		if err := r.edit(path, nil, data); err != nil {
			return err
		}
	}
	return nil
}

// covers reports whether the baseline of a directory can have entries for the files in
// dir. Between the two there can be one beside rules, which has only what they
// detect, but none of a module.
func (r *renamer) covers(record, dir string) bool {
	if !isBelow(record, dir) {
		return false
	}
	for ; dir != record; dir = filepath.Dir(dir) {
		if load.IsModuleRoot(dir) && slices.Contains(r.tree.Records, dir) {
			return false
		}
	}
	return true
}

// renamesFor returns what a record has to be told, or nothing when it covers no
// configuration that sees the rule.
func (r *renamer) renamesFor(dir string, record *baseline.Record) (baseline.Renames, error) {
	for _, m := range record.Mentions(r.new) {
		whose, _, err := r.ownerOfMention(dir, record, m, r.new)
		if err != nil {
			return nil, err
		}
		// What was allowed for that rule would be allowed for this one. Its hash alone
		// is enough, since a configuration can see that rule later.
		if whose != theirs || m == (baseline.Mention{}) {
			return nil, fmt.Errorf("the baseline in %s has %s already, from another rule: choose another ID", r.rel(filepath.Join(dir, ".golyze")), r.new)
		}
	}
	scoped, mine, other := baseline.Renames{}, false, false
	// A key for a golyze.yaml that is not there would stand for one that comes later.
	bare := false
	add := func(file string, whose owner) {
		to := r.old
		if whose == ours {
			mine, to = true, r.new
			bare = bare || file == ""
		} else {
			other = true
		}
		if file != "" {
			scoped[baseline.ScopedID(file, r.old)] = to
		}
	}
	// Another branch can record something for a configuration that has nothing yet.
	if !record.Empty() {
		if sameFile(filepath.Join(dir, ".golyze", "rules"), r.home) {
			add(r.beside(dir), ours)
		}
		for _, c := range slices.Concat(r.seeing, r.others) {
			if !r.covers(dir, filepath.Dir(c.Path)) && r.lookup.Path(dir) != c.Path {
				continue
			}
			if whose, err := r.ownerOf(c, r.old); err != nil {
				return nil, err
			} else if whose != nobodys {
				file, err := filepath.Rel(dir, c.Path)
				if err != nil {
					return nil, err
				}
				add(filepath.ToSlash(file), whose)
			}
		}
	}
	var gone []string
	for _, m := range record.Mentions(r.old) {
		whose, file, err := r.ownerOfMention(dir, record, m, r.old)
		if err != nil {
			return nil, err
		}
		if whose == ours {
			r.named = true
		}
		// What a rule left that is gone stays its own: another rule there can have
		// the new ID. The hash of one is no configuration's.
		if m.File != "" && !config.Exists(filepath.Join(dir, filepath.FromSlash(m.File))) {
			gone = append(gone, m.File)
		} else if m != (baseline.Mention{}) || whose != nobodys {
			add(file, whose)
		} else if key := baseline.ScopedID(file, r.old); file != "" && scoped[key] == "" {
			scoped[key] = r.old
		}
	}
	if !mine {
		return nil, nil
	}
	// For the files that none of these configurations applies to: those of one that is
	// gone, or that are linted with --config.
	if !other || r.everywhere || bare {
		scoped[r.old] = r.new
	}
	// The files of a configuration that is gone have the next one above.
	above := maps.Clone(scoped)
	for _, file := range gone {
		scoped[baseline.ScopedID(file, r.old)] = above.For(path.Dir(file), r.old)
	}
	if !other {
		maps.DeleteFunc(scoped, func(key, _ string) bool {
			file, _, some := strings.Cut(key, ":"+r.old)
			return some && !baseline.IsConfigName(file)
		})
	}
	return scoped, nil
}

// goRulesFor returns the hash of the Go rules beside a record when it accepted them
// as they were before the rename. It is an error when the baseline tells that the
// analyzer is another rule, or cannot tell, since that rule must not take over what
// the old one was recorded with.
func (r *renamer) goRulesFor(dir string, record *baseline.Record) (map[string]string, error) {
	rules := filepath.Join(dir, ".golyze", "rules")
	seen := slices.ContainsFunc(r.seeing, func(c *config.Config) bool {
		return slices.ContainsFunc(c.RuleDirs, func(dir string) bool { return sameFile(dir, rules) })
	})
	in, name := r.rel(filepath.Join(dir, ".golyze")), strings.TrimPrefix(r.new, local)
	if r.goRule && seen && record.HasRule(r.old) {
		// The rule can have been a pattern rule before it was an analyzer.
		if home, err := baseline.Load(filepath.Dir(filepath.Dir(r.home))); err != nil {
			return nil, err
		} else if !home.AcceptsRule(baseline.GoRules, r.goRulesBefore()) {
			return nil, fmt.Errorf("the baseline in %s has %s as a pattern rule, so the analyzer %s is another rule", in, r.old, name)
		}
	}
	if !record.HasRule(baseline.GoRules) {
		return nil, nil
	}
	now := ""
	if load.IsModuleRoot(rules) {
		now = detects.ReadGoModule(rules).Hash
	}
	accepted, before := record.AcceptsRule(baseline.GoRules, now), now
	// An accepted rule with the new ID could take the place of this one later, also
	// where no configuration sees it now. Names are only known of the rules that are
	// there, so they have to be the accepted ones.
	switch {
	case r.goRule && sameFile(rules, r.home):
		if before = r.goRulesBefore(); record.AcceptsRule(baseline.GoRules, before) {
			break
		}
		if accepted {
			return nil, fmt.Errorf("the baseline in %s accepted the Go rules with an analyzer %s already, so it is another rule than %s", in, name, r.old)
		}
		return nil, fmt.Errorf("more changed in the Go rules in %s than the text after Name, so nothing tells that %s is %s: undo the rest, and change it after the rename", r.rel(rules), name, r.old)
	case accepted:
		if names, err := r.goNames(rules); err != nil {
			return nil, err
		} else if slices.Contains(names, name) {
			return nil, fmt.Errorf("the baseline in %s has %s already, from an analyzer: choose another ID", in, r.new)
		}
	case now == "":
		return nil, fmt.Errorf("the baseline in %s accepted Go rules that are gone, and one of them could have the ID %s: put them back, or remove what it has for %s", in, r.new, baseline.GoRules)
	default:
		return nil, fmt.Errorf("the Go rules in %s are not those that the baseline accepted, and one of those could have the ID %s: undo the change, or have it approved first", r.rel(rules), r.new)
	}
	after := detects.ReadGoModuleAs(rules, func(path string, data []byte) []byte {
		if f, ok := r.edits[real(path)]; ok {
			return f.After
		}
		return data
	}).Hash
	switch {
	case record.AcceptsRule(baseline.GoRules, after):
		return nil, nil
	case record.AcceptsRule(baseline.GoRules, before):
		return map[string]string{baseline.GoRules: after}, nil
	}
	return nil, nil
}

// goRulesBefore returns the hash of the Go rules with the old name put back.
func (r *renamer) goRulesBefore() string {
	return detects.ReadGoModuleAs(r.home, func(_ string, data []byte) []byte {
		return rename.Analyzer(data, strings.TrimPrefix(r.new, local), strings.TrimPrefix(r.old, local))
	}).Hash
}
