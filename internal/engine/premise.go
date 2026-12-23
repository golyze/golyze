package engine

import (
	"cmp"
	"fmt"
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
// `rules`, or else those in overrides that turn it on.
func setting(c *config.Config, id string) []report.RuleEntry {
	at := func(r config.Rule) report.RuleEntry { return report.RuleEntry{Filename: r.Source, Line: r.Line} }
	if r := c.Rules[id]; r.Source != "" && !strings.HasPrefix(r.Source, "golyze:") {
		return []report.RuleEntry{at(r)}
	}
	var out []report.RuleEntry
	for _, o := range c.Overrides {
		if r, ok := o.Rules[id]; ok && r.Level != config.Off {
			out = append(out, at(r))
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
	type key struct{ rule, dir string }
	found := map[key]*report.NotNeeded{}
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
			k := key{chk.ID(), dir}
			n := found[k]
			if n == nil {
				n = &report.NotNeeded{Rule: chk.ID(), GoMod: filepath.Join(dir, "go.mod"), Premise: failure.Premise, Found: failure.Found, Module: failure.Module, Removable: true}
				found[k] = n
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
		return cmp.Or(strings.Compare(a.dir, b.dir), strings.Compare(a.rule, b.rule))
	}) {
		n := found[k]
		if slices.ContainsFunc(n.Config, func(e report.RuleEntry) bool { return stillHeld[e] }) {
			n.Removable = false
		}
		slices.SortFunc(n.Config, func(a, b report.RuleEntry) int {
			return cmp.Or(strings.Compare(a.Filename, b.Filename), cmp.Compare(a.Line, b.Line))
		})
		out = append(out, *n)
	}
	return out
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
