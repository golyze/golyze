package cli

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/report"
)

// updateCommands makes each golyze baseline update that a line of golyze run names, so that
// no line has to know what the command needs to do what the line says.
type updateCommands struct {
	dir, config string // where golyze runs, and --config
	// targets and rules are those of the run, and tags those that it built with.
	targets, rules, tags []string
	// unbuilt are the modules without a package in the build of the run.
	unbuilt []string
	c       *comparison // nil without --new
	modules map[string]*moduleRecording
}

// in returns the command for a module.
func (u *updateCommands) in(module string) *moduleRecording {
	m := u.modules[module]
	if m == nil {
		m = &moduleRecording{u: u, module: module}
		m.compare()
		if u.modules == nil {
			u.modules = map[string]*moduleRecording{}
		}
		u.modules[module] = m
	}
	return m
}

// ofRun returns the command for all that the run covers, without --new.
func (u *updateCommands) ofRun(found []report.Issue) string {
	command := updateFor(u.tags, filesOf(found))
	if u.config != "" {
		command += " --config " + shellArg(u.config)
	}
	if len(u.rules) > 0 {
		command += " --rules " + shellArg(strings.Join(u.rules, ","))
	}
	for _, arg := range u.targets {
		command += " " + baseline.ShellQuote(escape.Operand(arg))
	}
	return command
}

// moduleRecording is what golyze baseline update does for a module when it compares with
// what the run compared with.
type moduleRecording struct {
	u      *updateCommands
	module string
	// none: no command records what the lines are about and nothing else.
	none bool
	// elsewhere: that is since the command by itself compares with another commit.
	elsewhere bool
}

// compare finds whether the command compares with what the run did.
func (m *moduleRecording) compare() {
	c := m.u.c
	if c == nil {
		return
	}
	record, err := baseline.Load(m.module)
	if err != nil || len(c.now.Errors) > 0 || len(c.undecided(m.module, record.Above(c.now.Entries()[m.module]))) > 0 {
		m.none = true // it would write nothing
		return
	}
	repo, ref, err := openForBase(m.module, "")
	switch {
	case repo == nil || repo.Root != c.repo.Root:
		m.none = true // a submodule, whose changes this repository does not know
	case err != nil || ref.Commit != c.reference.Commit:
		m.none, m.elsewhere = true, true
	}
}

// baseForConflict returns the --base with which golyze baseline update compares a module
// with the reference of golyze run --new=rev, or "" for what it takes by itself. That can
// be an older commit, which the commits of the branch come after: with a --base, the
// command would record what is wrong in them.
func baseForConflict(module, rev string, of *changed.Repo, reference changed.Reference) string {
	repo, ref, err := openForBase(module, "")
	switch {
	case repo == nil || repo.Root != of.Root:
		return ""
	case err == nil && ref.Commit == reference.Commit:
		return ""
	case err != nil || !repo.IsAncestor(ref, reference) || repo.IsOtherBranch(rev):
		return rev
	}
	return ""
}

// editsSince finds what differs from a reference, and returns nil when no Go file does.
func editsSince(repo *changed.Repo, ref changed.Reference) (*changed.Edits, error) {
	diff, err := repo.Diff(ref)
	if err != nil || diff.Empty() {
		return nil, err
	}
	edits, err := repo.Edits(ref, diff, func(_ string, data []byte) []byte { return data })
	if err != nil {
		return nil, err
	}
	edits.Checked = func(string) bool { return true } // golyze baseline update refuses no others
	return edits, nil
}

// edits returns what differs from what the command compares with, or nil when no Go file
// does and it takes out all that is gone. It returns false when it cannot tell.
func (m *moduleRecording) edits() (*changed.Edits, bool) {
	c := m.u.c
	switch {
	case m.none:
		return nil, false
	case c == nil:
		repo, ref, err := openForBase(m.module, "")
		if err != nil {
			return nil, false
		}
		edits, err := editsSince(repo, ref)
		return edits, err == nil
	case c.diff.Empty():
		return nil, true
	}
	return c.edits, c.edits != nil
}

// command returns the golyze baseline update for a shell in the directory of the run. It
// has the settings that the files need on another system, and covers no more than the run
// lists. It is "" when the command would compare with another commit than the run.
func (m *moduleRecording) command(files []string) string {
	if m.elsewhere {
		return ""
	}
	command := updateFor(m.u.tags, files)
	from, to := pathname.Real(m.u.dir), pathname.Real(m.module)
	to = cmp.Or(byLinkOfWork(from, to), to)
	if at := m.u.config; at != "" {
		if elsewhere := baseline.CommandIn(from, to, "") != ""; elsewhere && !filepath.IsAbs(at) {
			at = filepath.Join(from, at)
			if rel, err := filepath.Rel(to, at); err == nil && filepath.Join(pathname.Real(to), rel) == at {
				at = rel
			}
		}
		command += " --config " + shellArg(at)
	}
	command += sameScope(from, to, m.u.targets, m.u.rules)
	if slices.Contains(m.u.unbuilt, m.module) {
		command += " work" // the only target that passes over such a module
	}
	return baseline.CommandIn(from, to, command)
}

// updateFor returns a golyze baseline update that sees the same in some files as a run with
// tags, with the settings that it needs on another system, such as GOOS=linux.
func updateFor(tags, files []string) string {
	command := baseline.UpdateCommand
	if setting := buildSetting(load.SettingsFor(tags, files)); setting != "" {
		command = setting + " " + command
	}
	return command
}

// renamedFiles returns, by module, the files with the findings that may be of declarations
// with another name before.
func renamedFiles(res *engine.Result) map[string][]string {
	found := map[string][]report.Issue{}
	for _, g := range res.OfBaseline.Renamed {
		found[g.Module] = append(found[g.Module], res.Issues[g.Issue])
	}
	out := map[string][]string{}
	for module, issues := range found {
		out[module] = filesOf(issues)
	}
	return out
}
