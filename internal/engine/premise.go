package engine

import (
	"cmp"
	"fmt"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pattern"
	"github.com/golyze/golyze/internal/premise"
	"github.com/golyze/golyze/internal/report"
)

// premiseOf returns the premise of a rule under a configuration, or nil. An
// override does not change it, so only the entry under `rules` has one.
// written is the file of a pattern rule, nil for another rule.
func premiseOf(c *config.Config, chk *linters.Check, written *pattern.Rule) *premise.Premise {
	if chk.Linter.Name != "local" {
		return nil
	}
	if p := c.Rules[chk.ID()].Premise; p != nil {
		return p
	}
	if written != nil {
		return written.Premise
	}
	return nil
}

// Premised is the premise of a rule as it is shown to a user.
type Premised struct {
	// Premise is what the rule depends on, or "". Unmet is what the go.mod of
	// the module has instead, when it does not hold.
	Premise string
	Unmet   *premise.Failure
}

// premisedIn judges a premise by the module that dir is in. Outside a module,
// or with a go.mod that cannot be read, nothing is unmet.
func premisedIn(pr *premise.Premise, dir string) Premised {
	if pr == nil {
		return Premised{}
	}
	out := Premised{Premise: pr.String()}
	if mod := moduleDir(dir); mod != "" {
		if f := moduleFile(mod); f != nil {
			out.Unmet = pr.Check(f)
		}
	}
	return out
}

// checkPremise rejects a premise that golyze.yaml cannot give a rule.
func (f *fileOptions) checkPremise(c *config.Config, id string, chk *linters.Check) error {
	switch {
	case c.Rules[id].Premise == nil || chk == nil:
		return nil
	case chk.Linter.Name != "local":
		return fmt.Errorf("%s: premise is only for the repository's own rules", id)
	}
	if r := f.local.patterns[chk]; r != nil && r.Premise != nil {
		return fmt.Errorf("%s: premise is declared both here and in %s: keep one", id, r.File)
	}
	return nil
}

// checkStyle rejects the mark of a style rule where golyze.yaml cannot give it.
func (f *fileOptions) checkStyle(c *config.Config, id string, chk *linters.Check) error {
	switch {
	case c.Rules[id].Style == nil || chk == nil:
		return nil
	case chk.Linter.Name != "local":
		return fmt.Errorf("%s: style is only for the repository's own rules", id)
	}
	if r := f.local.patterns[chk]; r != nil {
		return fmt.Errorf("%s: style belongs in the file of a pattern rule, %s", id, r.File)
	}
	return nil
}

// moduleFile reads the go.mod in dir. Nil, which keeps every premise, is for
// one that cannot be read: go list has accepted it or reported it.
func moduleFile(dir string) *modfile.File {
	path := filepath.Join(dir, "go.mod")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	f, err := modfile.ParseLax(path, data, nil)
	if err != nil {
		return nil
	}
	return f
}

// setting lists the places of a configuration that set a rule: its entry under
// `rules`, and those in overrides that turn it on, which would keep it running
// without the first.
func setting(c *config.Config, id string) []report.RuleEntry {
	var out []report.RuleEntry
	add := func(r config.Rule) {
		if r.Source != "" && !strings.HasPrefix(r.Source, "golyze:") {
			out = append(out, report.RuleEntry{Filename: r.Source, Line: r.Line})
		}
	}
	add(c.Rules[id])
	for _, o := range c.Overrides {
		if r, ok := o.Rules[id]; ok && r.Level != config.Off {
			add(r)
		}
	}
	return out
}

// below reports whether path is in dir or under it.
func below(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

// goModNow returns the go.mod that the files in dir have now, the nearest one.
// --new judges the code before the change by it, as by the current
// configuration: otherwise a change that makes a premise hold, or that puts a
// package in another module, would add every old finding. It records where it
// looked, so that a go.mod added there is seen.
func (s *scope) goModNow(c *config.Config, dir string) string {
	dir = filepath.Dir(c.Current(filepath.Join(dir, "_.go")))
	for {
		path := filepath.Join(dir, "go.mod")
		s.premiseFiles = append(s.premiseFiles, path)
		if _, err := os.Stat(path); err == nil || filepath.Dir(dir) == dir {
			return path
		}
		dir = filepath.Dir(dir)
	}
}

// conditional is an enabled rule with a premise. Its check is nil when only
// another golyze has it.
type conditional struct {
	id      string
	chk     *linters.Check
	premise *premise.Premise
}

// conditionals lists the enabled rules of a configuration that have a premise.
// Only golyze.yaml gives a Go rule one, so this needs no golyze with the rule.
func (s *scope) conditionals(c *config.Config) []conditional {
	var out []conditional
	for _, chk := range s.enabled[c] {
		if pr := premiseOf(c, chk, s.local.patterns[chk]); pr != nil {
			out = append(out, conditional{chk.ID(), chk, pr})
		}
	}
	if _, elsewhere := s.elsewhere[c]; elsewhere {
		for _, id := range c.Enabled() {
			pr := c.Rules[id].Premise
			if pr != nil && strings.HasPrefix(id, "local/") && !slices.ContainsFunc(out, func(r conditional) bool { return r.id == id }) {
				out = append(out, conditional{id, nil, pr})
			}
		}
	}
	return out
}

// retire finds, for each root of a main module, the rules that are not needed
// there, which report nothing on it. notNeeded, which can read directories,
// returns one entry per rule and module, and one per failing part where
// configurations of a module give the rule different premises.
func (s *scope) retire(roots []*load.Package) (notNeeded func() []report.NotNeeded) {
	// Configurations can mean other rules by one ID, with other premises.
	type key struct{ rule, dir, premise string }
	found := map[key]*report.NotNeeded{}
	// premises are all those behind an entry: they can differ in parts that the
	// failing one hides.
	premises := map[key][]*premise.Premise{}
	// replaced are the entries that would apply again without those listed.
	replaced := map[key][]report.RuleEntry{}
	// stillHeld are the entries that a module of the run needs.
	stillHeld := map[report.RuleEntry]bool{}
	files := map[string]*modfile.File{}
	goMods := map[string]string{} // by package directory
	s.retired = map[*load.Package]map[*linters.Check]bool{}
	rules := map[*config.Config][]conditional{}
	for _, p := range roots {
		if p.Module == nil || !p.Module.Main || p.Module.Dir == "" {
			continue
		}
		c, dir := s.files[p], p.Module.Dir
		if _, ok := rules[c]; !ok {
			rules[c] = s.conditionals(c)
		}
		for _, r := range rules[c] {
			id, pr := r.id, r.premise
			path, ok := goMods[p.Dir]
			if !ok {
				path = s.goModNow(c, p.Dir)
				goMods[p.Dir] = path
			}
			f, read := files[path]
			if !read {
				f = moduleFile(filepath.Dir(path))
				files[path] = f
			}
			if f == nil {
				continue
			}
			entries := setting(c, id)
			failure := pr.Check(f)
			if failure == nil {
				for _, e := range entries {
					stillHeld[e] = true
				}
				continue
			}
			if r.chk != nil {
				if s.retired[p] == nil {
					s.retired[p] = map[*linters.Check]bool{}
				}
				s.retired[p][r.chk] = true
			}
			k := key{id, dir, failure.Premise}
			if !slices.Contains(premises[k], pr) {
				premises[k] = append(premises[k], pr)
			}
			n := found[k]
			if n == nil {
				n = &report.NotNeeded{Rule: id, GoMod: filepath.Join(dir, "go.mod"), Premise: failure.Premise, Found: failure.Found, Module: failure.Module, Removable: true}
				found[k] = n
			}
			for e := c.Rules[id].Replaces; e != nil; e = e.Replaces {
				replaced[k] = append(replaced[k], report.RuleEntry{Filename: e.Source, Line: e.Line})
			}
			for _, e := range entries {
				// A file that a configuration extends, or one above the
				// module, can set the rule for other modules too.
				if e.Filename != c.Path || !below(dir, e.Filename) {
					n.Removable = false
				}
				if !slices.Contains(n.Config, e) {
					n.Config = append(n.Config, e)
				}
			}
		}
	}
	return func() []report.NotNeeded {
		var out []report.NotNeeded
		for _, k := range slices.SortedFunc(maps.Keys(found), func(a, b key) int {
			return cmp.Or(strings.Compare(a.dir, b.dir), strings.Compare(a.rule, b.rule), strings.Compare(a.premise, b.premise))
		}) {
			n := found[k]
			unlisted := func(e report.RuleEntry) bool { return !slices.Contains(n.Config, e) }
			if slices.ContainsFunc(n.Config, func(e report.RuleEntry) bool { return stillHeld[e] }) || slices.ContainsFunc(replaced[k], unlisted) {
				n.Removable = false
			}
			// go lints no nested module with this one, and its files can have the
			// same golyze.yaml.
			for _, e := range n.Config {
				for _, pr := range premises[k] {
					if n.Removable && s.neededBelow(filepath.Dir(e.Filename), k.dir, pr) {
						n.Removable = false
					}
				}
			}
			slices.SortFunc(n.Config, func(a, b report.RuleEntry) int {
				return cmp.Or(strings.Compare(a.Filename, b.Filename), cmp.Compare(a.Line, b.Line))
			})
			out = append(out, *n)
		}
		return out
	}
}

// neededBelow reports whether a module under root, other than the one in
// module, keeps the premise.
func (s *scope) neededBelow(root, module string, pr *premise.Premise) bool {
	for dir, f := range s.modulesUnder(root) {
		if dir != module && (f == nil || pr.Check(f) == nil) {
			return true
		}
	}
	return false
}

// modulesUnder returns the go.mod files of the modules in and under root, by
// directory, and records that the run read them.
func (s *scope) modulesUnder(root string) map[string]*modfile.File {
	if out, ok := s.under[root]; ok {
		return out
	}
	out := map[string]*modfile.File{}
	// WalkDir does not go into a root that is a symbolic link.
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		real = root
	}
	_ = filepath.WalkDir(real, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if name := d.Name(); d.IsDir() {
			if path != real && load.SkippedDir(name) {
				return filepath.SkipDir
			}
		} else if name == "go.mod" {
			if rel, err := filepath.Rel(real, path); err == nil {
				path = filepath.Join(root, rel)
				s.premiseFiles = append(s.premiseFiles, path)
				out[filepath.Dir(path)] = moduleFile(filepath.Dir(path))
			}
		}
		return nil
	})
	if s.under == nil {
		s.under = map[string]map[string]*modfile.File{}
	}
	s.under[root] = out
	return out
}

// CoversModule reports whether a run of the targets alone would check a file of
// the module that has this go.mod. Covers does not count a named file for that.
func (t *Targets) CoversModule(gomod string) (bool, error) {
	ok, err := t.Covers(report.Issue{Pos: token.Position{Filename: gomod}})
	if ok || err != nil {
		return ok, err
	}
	dir := t.realDir(filepath.Dir(gomod))
	return slices.ContainsFunc(t.t.files, func(f namedFile) bool { return moduleDir(t.realDir(f.dir)) == dir }), nil
}

// retiredIDs lists, sorted, the rules that are not needed for p.
func (s *scope) retiredIDs(p *load.Package) []string {
	var out []string
	for chk := range s.retired[p] {
		out = append(out, chk.ID())
	}
	slices.Sort(out)
	return out
}
