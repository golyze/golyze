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
	"github.com/golyze/golyze/internal/premise"
	"github.com/golyze/golyze/internal/report"
)

// premiseOf returns the premise of a rule under a configuration, or nil. An
// override does not change it, so only the entry under `rules` has one.
func (f *fileOptions) premiseOf(c *config.Config, chk *linters.Check) *premise.Premise {
	if chk.Linter.Name != "local" {
		return nil
	}
	if p := c.Rules[chk.ID()].Premise; p != nil {
		return p
	}
	if r := f.local.patterns[chk]; r != nil {
		return r.Premise
	}
	return nil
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

// checkPremises finds, for each root of a main module, the rules that are not
// needed there, which report nothing on it. It returns one entry per rule and
// module.
func (s *scope) checkPremises(roots []*load.Package) []report.NotNeeded {
	// Configurations can mean other rules by one ID, with other premises.
	type key struct{ rule, dir, premise string }
	found := map[key]*report.NotNeeded{}
	premises := map[key]*premise.Premise{}
	// replaced are the entries that would apply again without those listed.
	replaced := map[key][]report.RuleEntry{}
	// stillHeld are the entries that a module of the run needs.
	stillHeld := map[report.RuleEntry]bool{}
	files := map[string]*modfile.File{}
	s.retired = map[*load.Package]map[*linters.Check]bool{}
	for _, p := range roots {
		if p.Module == nil || !p.Module.Main || p.Module.Dir == "" {
			continue
		}
		c, dir := s.files[p], p.Module.Dir
		for _, chk := range s.enabled[c] {
			pr := s.premiseOf(c, chk)
			if pr == nil {
				continue
			}
			f, read := files[dir]
			if !read {
				f = moduleFile(dir)
				files[dir] = f
			}
			if f == nil {
				continue
			}
			entries := setting(c, chk.ID())
			failure := pr.Check(f)
			if failure == nil {
				for _, e := range entries {
					stillHeld[e] = true
				}
				continue
			}
			if s.retired[p] == nil {
				s.retired[p] = map[*linters.Check]bool{}
			}
			s.retired[p][chk] = true
			k := key{chk.ID(), dir, failure.Premise}
			premises[k] = pr
			n := found[k]
			if n == nil {
				n = &report.NotNeeded{Rule: chk.ID(), GoMod: filepath.Join(dir, "go.mod"), Premise: failure.Premise, Found: failure.Found, Module: failure.Module, Removable: true}
				found[k] = n
			}
			for r := c.Rules[chk.ID()].Replaces; r != nil; r = r.Replaces {
				replaced[k] = append(replaced[k], report.RuleEntry{Filename: r.Source, Line: r.Line})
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
			if n.Removable && s.neededBelow(filepath.Dir(e.Filename), k.dir, premises[k]) {
				n.Removable = false
			}
		}
		slices.SortFunc(n.Config, func(a, b report.RuleEntry) int {
			return cmp.Or(strings.Compare(a.Filename, b.Filename), cmp.Compare(a.Line, b.Line))
		})
		out = append(out, *n)
	}
	return out
}

// neededBelow reports whether a module under root, other than the one in
// module, keeps the premise. It records the go.mod files it read.
func (s *scope) neededBelow(root, module string, pr *premise.Premise) bool {
	needed := false
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if name := d.Name(); d.IsDir() {
			if path != root && (name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
				return filepath.SkipDir
			}
		} else if dir := filepath.Dir(path); name == "go.mod" && dir != module {
			s.nestedModules = append(s.nestedModules, path)
			if f := moduleFile(dir); f == nil || pr.Check(f) == nil {
				needed = true
			}
		}
		return nil
	})
	return needed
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
