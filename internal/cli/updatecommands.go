package cli

import (
	"go/token"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/report"
)

// updateCommands makes each golyze baseline update that a line of golyze run names, so that
// no line has to know what the command needs to do what the line says.
type updateCommands struct {
	dir, config string // where golyze runs, and --config
	rev         string // of --new=REV
	// targets and rules are those of the run, and tags those that it built with.
	targets, rules, tags []string
	c                    *comparison // nil without --new
	modules              map[string]*moduleRecording
	// compared is what a command without --base finds.
	compared func() (*comparison, error)
}

// comparedByItself returns the function that compares as golyze baseline update without
// --base does, once. o are the options of the run.
func comparedByItself(o engine.Options) func() (*comparison, error) {
	o.Warn, o.Log, o.Progress, o.Timing, o.Fewer = io.Discard, nil, false, false, false
	return sync.OnceValues(func() (*comparison, error) { return runChanged(o, newFlag{base: true}, false) })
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
		command += " " + baseline.ShellQuote(arg)
	}
	return command
}

// moduleRecording is what golyze baseline update does for a module when it compares with
// what the run compared with, or else with an older commit.
type moduleRecording struct {
	u      *updateCommands
	module string
	base   string // for --base
	// none: no command records what the lines are about and nothing else.
	none bool
	// older is set when the command compares with an older commit than the run, and since
	// has the edits since then. It can refuse what is in them.
	older string
	since *changed.Edits  // or nil when no Go file differs
	above baseline.Counts // what the record lacks
	// wrote are the findings in code that is new for the command. See refuses.
	wrote    map[finding]bool
	compares bool
}

// compare finds what the command compares with. Without --new, that is what it takes by
// itself.
func (m *moduleRecording) compare() {
	c := m.u.c
	if c == nil {
		return
	}
	record, err := baseline.Load(m.module)
	if err == nil {
		m.above = record.Above(c.now.Entries()[m.module])
	}
	if err != nil || len(c.now.Errors) > 0 || len(c.undecided(m.module, m.above)) > 0 {
		m.none = true // it would write nothing
		return
	}
	base, older, ok := baseToRecord(m.module, m.u.rev, c.repo, c.reference)
	if m.base, m.none = base, !ok; older == nil {
		return
	}
	if m.none = m.recordsNew(); m.none {
		return
	}
	if m.since, err = editsSince(c.repo, *older); err != nil {
		m.none = true
		return
	}
	m.older = older.Name
}

// recordsNew reports whether the command would record a finding that the run reports in
// code that the change wrote. The commits since the older one can have fixed or removed what
// the change adds again, so that it is old for the command.
func (m *moduleRecording) recordsNew() bool {
	c := m.u.c
	return slices.ContainsFunc(c.added, func(is report.Issue) bool {
		if in, _, ok := c.now.EntryOf(is); !ok || in != m.module || !slices.Contains(c.wrote, is) {
			return false
		}
		refuses, known := m.refuses(is)
		return !refuses || !known
	})
}

// refuses reports whether the command, which compares with an older commit, takes a finding
// for one in new code. known is false when that comparison does not work.
func (m *moduleRecording) refuses(is report.Issue) (refuses, known bool) {
	if m.wrote == nil {
		m.wrote = map[finding]bool{}
		by, err := m.u.compared()
		m.compares = err == nil && len(by.now.Errors) == 0 && len(by.undecided(m.module, m.above)) == 0
		if m.compares {
			for _, is := range by.wrote {
				m.wrote[inBothRuns(is)] = true
			}
		}
	}
	return m.wrote[inBothRuns(is)], m.compares
}

// finding is what is the same of a finding in two runs.
type finding struct {
	pos        token.Position
	rule, text string
}

func inBothRuns(is report.Issue) finding { return finding{is.Pos, is.Rule, is.Text} }

// baseToRecord returns the --base with which golyze baseline update compares a module with
// the reference of golyze run --new=rev, or "" for what it takes by itself, and false when
// none does. It returns that commit too when it is an older one, which the commits of the
// branch come after: with a --base, the command would record what is wrong in them.
func baseToRecord(module, rev string, of *changed.Repo, reference changed.Reference) (base string, older *changed.Reference, ok bool) {
	repo, ref, err := openForBase(module, "")
	switch {
	case repo == nil || repo.Root != of.Root:
		return "", nil, false // a submodule, whose changes this repository does not know
	case err == nil && ref.Commit == reference.Commit:
		return "", nil, true
	case rev == "":
		return "", nil, false // in a cherry-pick, the command compares with HEAD
	case err != nil || !repo.IsAncestor(ref, reference) || repo.IsOtherBranch(rev):
		return rev, nil, true
	}
	return "", &ref, true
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

// takes divides old findings into those that the command records, and those that it can
// refuse.
func (m *moduleRecording) takes(found []report.Issue) (recorded, others []report.Issue) {
	for _, is := range found {
		refused := m.none
		// Edited code can still have an old finding, as in a declaration that got another name.
		if !refused && m.since != nil && m.since.Wrote(is) {
			refuses, known := m.refuses(is)
			refused = refuses || !known
		}
		if refused {
			others = append(others, is)
		} else {
			recorded = append(recorded, is)
		}
	}
	return recorded, others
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
	case m.older != "":
		return m.since, true
	case c.diff.Empty():
		return nil, true
	}
	return c.edits, c.edits != nil
}

// command returns the golyze baseline update for a shell in the directory of the run. It
// has the settings that the files need on another system, and covers no more than the run
// lists.
func (m *moduleRecording) command(files []string) string {
	command := updateFor(m.u.tags, files)
	if m.base != "" {
		command += " --base=" + shellArg(m.base)
	}
	from, to := pathname.Real(m.u.dir), pathname.Real(m.module)
	if at := m.u.config; at != "" {
		if elsewhere := baseline.CommandIn(from, to, "") != ""; elsewhere && !filepath.IsAbs(at) {
			at = filepath.Join(from, at)
			if rel, err := filepath.Rel(to, at); err == nil {
				at = rel
			}
		}
		command += " --config " + shellArg(at)
	}
	return baseline.CommandIn(from, to, command+sameScope(from, to, m.u.targets, m.u.rules))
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
