package engine

import (
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/detects"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/pattern"
)

// RuleReader reads what the repository's own rules detect, each part of it once.
type RuleReader struct {
	// homes are the directories of the modules that have a Go rule, by its ID.
	homes  map[string][]string
	hashes map[string]string // by the file, or the directory, that they are of
	// What was read.
	files   []detects.File
	dirs    []detects.Dir
	records []*baseline.Record
}

// NewRuleReader returns one that takes every Go module that a configuration sees
// for the home of a Go rule.
func NewRuleReader() *RuleReader { return &RuleReader{hashes: map[string]string{}} }

// RuleReader returns one that knows the Go rules that the golyzes of the run have.
func (r *Result) RuleReader() *RuleReader { return readerFor(r.golyzes) }

func readerFor(others []golyzeWith) *RuleReader {
	out := NewRuleReader()
	out.homes = map[string][]string{}
	for _, g := range append([]golyzeWith{{Dirs: GoRuleModules, Rules: GoRuleNames(), Counts: GoRuleCounts}}, others...) {
		names := g.Rules
		for i, n := range g.Counts {
			if i >= len(g.Dirs) || n > len(names) {
				break
			}
			for _, name := range names[:n] {
				id := "local/" + name
				if !slices.Contains(out.homes[id], g.Dirs[i]) {
					out.homes[id] = append(out.homes[id], g.Dirs[i])
				}
			}
			names = names[n:]
		}
	}
	return out
}

// At returns a reader for another state of the repository, which has a directory
// of this one at another place.
func (rr *RuleReader) At(place func(dir string) string) *RuleReader {
	out := NewRuleReader()
	out.homes = map[string][]string{}
	for id, dirs := range rr.homes {
		for _, dir := range dirs {
			out.homes[id] = append(out.homes[id], place(dir))
		}
	}
	return out
}

func (rr *RuleReader) once(key string, hash func() string) string {
	h, ok := rr.hashes[key]
	if !ok {
		h = hash()
		rr.hashes[key] = h
	}
	return h
}

// patternRule returns the hash of a pattern rule, or "" without the file.
func (rr *RuleReader) patternRule(file string) string {
	return rr.once(file, func() string {
		f := detects.Read(file)
		rr.files = append(rr.files, f)
		if f.Info == nil {
			return ""
		}
		if detects.MarkedStyle(f.Data) {
			rr.hashes[baseline.StyleKey("", file)] = detects.Style()
		}
		return detects.Pattern(f.Data)
	})
}

// patternStyle returns the hash of the mark that a pattern rule has in its file, or
// "" without one.
func (rr *RuleReader) patternStyle(file string) string {
	rr.patternRule(file)
	return rr.hashes[baseline.StyleKey("", file)]
}

// goRules returns the hash of the Go rules in a directory, or "" without any.
func (rr *RuleReader) goRules(dir string) string {
	if len(goModules([]string{dir})) == 0 {
		return ""
	}
	return rr.once(dir, func() string {
		m := detects.ReadGoModule(dir)
		rr.files, rr.dirs = append(rr.files, m.Files...), append(rr.dirs, m.Dirs...)
		return m.Hash
	})
}

// partsOf lists what the rules of the repository detect that a configuration has
// at warning or error, for some files at least. from is the directory that relative
// paths in it start at. Each Go rule repeats the part that they all share.
func (rr *RuleReader) partsOf(from string, c *config.Config) []baseline.RulePart {
	abs := func(path string) string {
		if !filepath.IsAbs(path) {
			path = filepath.Join(from, path)
		}
		return path
	}
	var dirs []string
	for _, dir := range c.RuleDirs {
		dirs = append(dirs, abs(dir))
	}
	files := map[string]string{}
	for _, file := range pattern.Files(dirs) {
		files["local/"+strings.TrimSuffix(filepath.Base(file), ".yaml")] = file
	}
	mods := goModules(dirs)
	var out []baseline.RulePart
	for _, id := range requiredRules(c) {
		if file, ok := files[id]; ok {
			out = append(out, baseline.RulePart{Dir: aboveRules(filepath.Dir(file)), Key: id, Hash: rr.patternRule(file), Rule: id, File: file, Line: 1})
			if mark := rr.patternStyle(file); mark != "" {
				out = append(out, baseline.RulePart{Dir: aboveRules(filepath.Dir(file)), Key: baseline.StyleKey("", id), Hash: mark, Rule: id, File: file, Line: 1})
			}
		} else {
			homes := slices.DeleteFunc(slices.Clone(mods), func(m string) bool { return !slices.Contains(rr.homes[id], m) })
			guess := len(homes) == 0
			if guess {
				homes = mods
			}
			for _, m := range homes {
				out = append(out, baseline.RulePart{Dir: aboveRules(m), Key: baseline.GoRules, Hash: rr.goRules(m), Rule: id, File: filepath.Join(m, "go.mod"), Line: 1, Guess: guess})
			}
		}
		r := c.Rules[id]
		file := abs(r.Source)
		if marked(c, id) {
			out = append(out, baseline.RulePart{
				Dir: filepath.Dir(file), Key: baseline.StyleKey(filepath.Base(file), id), Hash: detects.Style(),
				Rule: id, File: file, Line: r.Line,
			})
		}
		if r.Premise != nil {
			out = append(out, baseline.RulePart{
				Dir: filepath.Dir(file), Key: baseline.PremiseKey(filepath.Base(file), id), Hash: detects.Premise(r.Premise),
				Rule: id, File: file, Line: r.Line,
			})
		}
	}
	return out
}

// requiredRules lists the repository's own rules that a configuration has at warning
// or error somewhere.
func requiredRules(c *config.Config) []string {
	var out []string
	add := func(rules map[string]config.Rule) {
		for id, r := range rules {
			if r.Level >= config.Warning && strings.HasPrefix(id, "local/") {
				out = append(out, id)
			}
		}
	}
	add(c.Rules)
	for _, o := range c.Overrides {
		add(o.Rules)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// aboveRules returns the directory whose .golyze has these rules.
func aboveRules(rules string) string { return filepath.Dir(filepath.Dir(rules)) }

// now returns the hash of a part as the files in a directory have it, and "" when
// there is none.
func (rr *RuleReader) now(dir, key string) (string, error) {
	k, ok := baseline.ParseRuleKey(key)
	rules := filepath.Join(dir, ".golyze", "rules")
	switch {
	case !ok:
		return "", nil
	case k.File != "":
		path := filepath.Join(dir, k.File)
		if !config.Exists(path) {
			return "", nil
		}
		c, err := config.Load(path, Presets)
		if err != nil {
			return "", &ConfigError{err}
		}
		id := "local/" + k.Name
		r := c.Rules[id]
		switch {
		case !sameDir(r.Source, path):
		case k.Style && marked(c, id):
			return detects.Style(), nil
		case !k.Style && r.Premise != nil:
			return detects.Premise(r.Premise), nil
		}
		return "", nil
	case k.Name == "":
		return rr.goRules(rules), nil
	case k.Style:
		return rr.patternStyle(filepath.Join(rules, k.Name+".yaml")), nil
	}
	return rr.patternRule(filepath.Join(rules, k.Name+".yaml")), nil
}

// unmarked is baseline.Rules.Unmarked.
func (rr *RuleReader) unmarked(dir, key string) (bool, error) {
	k, ok := baseline.ParseRuleKey(key)
	if !ok || !k.Style {
		return false, nil
	}
	if mark, err := rr.now(dir, key); mark != "" || err != nil {
		return false, err
	}
	id := "local/" + k.Name
	if k.File == "" {
		rule, err := rr.now(dir, id)
		return rule != "", err
	}
	path := filepath.Join(dir, k.File)
	if !config.Exists(path) {
		return false, nil
	}
	c, err := config.Load(path, Presets)
	if err != nil {
		return false, &ConfigError{err}
	}
	// Without the entry that had the mark, another one can still set the rule.
	_, ok = c.Rules[id]
	return ok || slices.ContainsFunc(c.Overrides, func(o config.Override) bool { _, in := o.Rules[id]; return in }), nil
}

// Nearest returns the nearest directory, from dir upwards, that has the part of a
// rule with a key, and the hash of that; "" when there is none.
func (rr *RuleReader) Nearest(dir, key string) (in, hash string, err error) {
	for {
		if hash, err = rr.now(dir, key); hash != "" || err != nil {
			return dir, hash, err
		}
		if dir == filepath.Dir(dir) {
			return "", "", nil
		}
		dir = filepath.Dir(dir)
	}
}

// changedRules reports the parts of the rules that a configuration, named file in
// the record, has at warning or error and that nobody approved.
func (rr *RuleReader) changedRules(o Options, records *baseline.Records, record *baseline.Record, file string, c *config.Config, level config.Level) ([]ConfigFinding, error) {
	var out []ConfigFinding
	judged, err := records.Judge(record, file, rr.partsOf(o.Dir, c))
	if err != nil {
		return nil, &ConfigError{err}
	}
	for _, j := range judged {
		p := j.RulePart
		if j.Verdict != baseline.Changed && j.Verdict != baseline.Unknown || slices.ContainsFunc(out, func(f ConfigFinding) bool { return f.Part.Same(p) }) {
			continue
		}
		is := configIssue(linters.WeakenedConfig, level, token.Position{Filename: p.File, Line: p.Line, Column: 1})
		is.Text, is.Hint = describePart(p, j.Verdict), rr.approvePartHint(o, p)
		out = append(out, ConfigFinding{Issue: is, Part: &p, File: file})
	}
	return out, nil
}

func describePart(p baseline.RulePart, verdict baseline.Verdict) string {
	if k, _ := baseline.ParseRuleKey(p.Key); k.Style {
		return p.Rule + " is marked as a style rule, so that golyze rule demote can lower it without asking, which is not approved"
	}
	what, changed := "what "+p.Rule+" detects", verdict == baseline.Changed
	if p.Key == baseline.GoRules {
		what = "the source of the Go rules here"
	} else if p.Key != p.Rule {
		what = "the premise of " + p.Rule
	}
	if changed {
		return what + " changed, which is not approved"
	}
	return what + " is not approved"
}

func (rr *RuleReader) approvePartHint(o Options, p baseline.RulePart) string {
	fix := "undo the change, and fix the code instead"
	if k, _ := baseline.ParseRuleKey(p.Key); k.Style {
		fix = "remove the mark"
	}
	command := "golyze approve " + baseline.ShellQuote(p.Key) + " --reason '...'"
	if in, _, err := rr.Nearest(o.Dir, p.Key); err != nil || !sameDir(in, p.Dir) {
		command = baseline.CommandAt(o.Dir, p.Dir, command)
	}
	if p.Recordable() != nil || escape.Needed(command) {
		return fix + "; it cannot be approved, because the path has a colon or a character that cannot be printed"
	}
	return fix + "; if it has to stay, ask the user, and after they agree run:\n" + command
}

// StyleApproved reports whether nothing is left to approve of the mark that a style
// rule has under a configuration of a module.
func (r *Result) StyleApproved(o Options, module string, record *baseline.Record, c *config.Config, id string) (bool, error) {
	rr := r.RuleReader()
	parts := slices.DeleteFunc(rr.partsOf(o.Dir, c), func(p baseline.RulePart) bool {
		k, _ := baseline.ParseRuleKey(p.Key)
		return p.Rule != id || !k.Style
	})
	judged, err := baseline.RecordsWith(record).Judge(record, ConfigName(o, module, c.Path), parts)
	return !slices.ContainsFunc(judged, func(j baseline.Judged) bool { return j.Verdict == baseline.Changed || j.Verdict == baseline.Unknown }), err
}

// RulesToRecord returns what the rules of the repository detect, of those that the
// configurations of a module have at warning or error, that no record accepts.
func (r *Result) RulesToRecord(o Options, module string, record *baseline.Record) ([]baseline.RulePart, error) {
	paths, ok := r.ModuleConfigs[module]
	if !ok {
		return nil, nil // not linted
	}
	var out []baseline.RulePart
	rr, records := r.RuleReader(), baseline.RecordsWith(record)
	for _, path := range paths {
		c, err := o.lookup().File(path)
		if err != nil {
			return nil, &ConfigError{err}
		}
		parts, err := rr.unrecorded(o, records, record, ConfigName(o, module, path), c)
		if err != nil {
			return nil, err
		}
		for _, j := range parts {
			out = append(out, j.RulePart)
		}
	}
	return out, nil
}

func (rr *RuleReader) unrecorded(o Options, records *baseline.Records, record *baseline.Record, file string, c *config.Config) ([]baseline.Judged, error) {
	judged, err := records.Judge(record, file, rr.partsOf(o.Dir, c))
	if err != nil {
		return nil, &ConfigError{err}
	}
	judged = slices.DeleteFunc(judged, func(j baseline.Judged) bool { return j.Verdict == baseline.Accepted })
	for _, j := range judged {
		if err := j.Recordable(); err != nil {
			return nil, &ConfigError{err}
		}
	}
	return judged, nil
}

// NewRules returns the parts of the rules that a new configuration of a module,
// named file in the record, has at warning or error and that need no approval. One
// that golyze reports for a configuration of the record does.
func (rr *RuleReader) NewRules(o Options, module string, record *baseline.Record, file string, c *config.Config) ([]baseline.RulePart, error) {
	records := baseline.RecordsWith(record)
	var reported []baseline.RulePart
	for _, name := range record.Summarized() {
		path := filepath.Join(module, filepath.FromSlash(name))
		if name == baseline.GoMod || !config.Exists(path) {
			continue
		}
		known, err := o.lookup().File(path)
		if err != nil {
			return nil, &ConfigError{err}
		}
		judged, err := records.Judge(record, name, rr.partsOf(o.Dir, known))
		if err != nil {
			return nil, &ConfigError{err}
		}
		for _, j := range judged {
			if j.Verdict == baseline.Unknown {
				reported = append(reported, j.RulePart)
			}
		}
	}
	parts, err := rr.unrecorded(o, records, record, file, c)
	var out []baseline.RulePart
	for _, j := range parts {
		if j.Verdict == baseline.Added && !slices.ContainsFunc(reported, j.Same) {
			out = append(out, j.RulePart)
		}
	}
	return out, err
}

// stamp notes in the manifest what the rules and their records were read from.
func (rr *RuleReader) stamp(m *manifest) {
	for _, f := range rr.files {
		if f.Info == nil {
			m.RecordFiles = append(m.RecordFiles, fileStamp{Path: f.Path, Size: noFile})
			continue
		}
		m.RecordFiles = append(m.RecordFiles, stampOf(f.Path, f.Info, f.Data))
	}
	for _, d := range rr.dirs {
		m.RecordDirs = append(m.RecordDirs, newDirStamp(d.Path, d.Info))
	}
	for _, r := range rr.records {
		m.stampRecord(r, func(string) bool { return false })
	}
}

// stampRecord notes what a record was read from. stamped tells of the directories
// that have a stamp already.
func (m *manifest) stampRecord(r *baseline.Record, stamped func(dir string) bool) {
	for _, d := range r.Dirs {
		m.RecordDirs = append(m.RecordDirs, newDirStamp(d.Path, d.Info))
	}
	for _, f := range r.Files {
		m.RecordFiles = append(m.RecordFiles, stampOf(f.Path, f.Info, f.Data))
	}
	for _, path := range r.Absent {
		// Its directory's stamp shows one that appears.
		if !stamped(filepath.Dir(path)) {
			m.RecordFiles = append(m.RecordFiles, fileStamp{Path: path, Size: noFile})
		}
	}
}

func stampOf(path string, info fs.FileInfo, data []byte) fileStamp {
	st := newFileStamp(path, info)
	st.Hash = contentHash(data)
	return st
}
