package cli

import (
	"path/filepath"
	"slices"

	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
)

// moduleSet are the modules that a run compares.
type moduleSet struct {
	repo *changed.Repo
	dir  string
	// own is the module of dir, or empty when it has none or the workspace leaves it out.
	// all are own, or the modules below dir, and those of the targets.
	own string
	all []string
	// workspace are the modules of the workspace, if there is one.
	workspace    []string
	hasWorkspace bool
	// named: there are targets.
	named bool
}

func newModuleSet(repo *changed.Repo, dir string, args []string, targets []string, own string) *moduleSet {
	m := &moduleSet{repo: repo, dir: dir, own: own, named: len(targets) > 0}
	m.workspace, m.hasWorkspace = repo.Workspace(dir)
	if m.hasWorkspace && !m.uses(own) {
		m.own = "" // go lints none that the workspace leaves out
	}
	m.all = []string{m.own}
	if m.own == "" && len(args) > 0 {
		m.all = m.workspace
	} else if m.own != "" {
		// A target can be in another module than dir.
		for _, p := range targets {
			from, _ := splitPattern(dir, p)
			in, err := moduleOf(repo, from)
			if err == nil && m.uses(in) && !slices.Contains(m.all, in) {
				m.all = append(m.all, in)
			}
		}
	}
	return m
}

// uses reports whether the workspace has a module.
func (m *moduleSet) uses(module string) bool {
	rel, inRepo := m.repo.RelDir(module)
	return inRepo && slices.Contains(m.workspace, filepath.Join(m.repo.Root, filepath.FromSlash(m.repo.NameForGo(rel))))
}

// of returns the module of a file, and whether the run compares it.
func (m *moduleSet) of(file string) (string, bool) {
	module, err := moduleOf(m.repo, filepath.Dir(file))
	if err != nil || module == "" {
		return "", false
	}
	// By name in the repository: the case of the spellings can differ.
	name, _ := m.repo.RelDir(module)
	if slices.ContainsFunc(m.all, func(w string) bool {
		n, ok := m.repo.RelDir(w)
		return ok && n == name
	}) {
		return module, true
	}
	// An import path names a module of the workspace that the
	// directories to load do not, and the targets narrow the files.
	if m.hasWorkspace && m.named && m.uses(module) {
		return module, true
	}
	// Above the modules of a workspace, the patterns are below dir.
	return module, pathname.Within(m.dir, file) && slices.Contains(m.all, "") && (!m.hasWorkspace || m.uses(module))
}

// modulesOfRun returns the modules whose record a run with these targets in dir can be
// about: also those of the workspace that have no package in this build, which a target
// for several modules passes over and Result.ModuleDirs lacks.
func modulesOfRun(dir string, targets []string, res *engine.Result) []string {
	out := slices.Clone(res.ModuleDirs)
	if len(targets) == 0 {
		return out
	}
	for _, m := range workspaceModules(dir) {
		if load.IsModuleRoot(m) && !slices.ContainsFunc(out, func(d string) bool { return pathname.Same(d, m) }) {
			out = append(out, m)
		}
	}
	slices.Sort(out)
	return out
}

// reaches reports whether the targets, of which there are some, name packages of a module
// or, where the build has none, the module itself.
func reaches(targets *engine.Targets, res *engine.Result, module string) (bool, error) {
	for _, p := range res.Packages[module] {
		if ok, err := targets.CoversPackage(p); ok || err != nil {
			return ok, err
		}
	}
	return targets.CoversFile(filepath.Join(module, "_.go"))
}
