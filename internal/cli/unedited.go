package cli

import (
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/report"
)

// uneditedCode has the added findings of a module that are in code that the change did
// not edit.
type uneditedCode struct {
	report.Unedited
	// named: the line above, about old findings of the module, names the same command.
	named bool
}

// findUnedited returns, by module, the findings that the change added in code that it
// did not edit, with the command that records them, also on another system. It leaves
// out each one that the command would not record, or that the change can have written.
// config and rev are --config and the revision of --new, and dir is where golyze runs.
func (c *comparison) findUnedited(dir, config, rev string) []uneditedCode {
	if !c.compared || len(c.now.Errors) > 0 {
		return nil
	}
	wrote := map[report.Issue]bool{}
	for _, is := range c.wrote {
		wrote[is] = true
	}
	refused := (&engine.Result{Kept: engine.Kept{Issues: c.wrote, ModuleDirs: c.now.ModuleDirs}}).Entries()
	in := map[string][]report.Issue{}
	for _, is := range c.added {
		// With a refused finding in its entry, the recorded number stays too low.
		if module, e, ok := c.now.EntryOf(is); ok && !wrote[is] && refused[module][e] == 0 {
			in[module] = append(in[module], is)
		}
	}
	var out []uneditedCode
	for _, module := range slices.Sorted(maps.Keys(in)) {
		record, err := baseline.Load(module)
		if err != nil || len(c.undecided(module, record.Above(c.now.Entries()[module]))) > 0 {
			continue
		}
		base, found := c.baseToRecord(module, rev, in[module])
		if found = c.withoutIgnored(found); len(found) == 0 {
			continue
		}
		u := uneditedCode{Unedited: report.Unedited{Command: c.updateIn(dir, config, base, module, found)}}
		if len(out) == 0 {
			of, command := c.lastUpdate()
			u.named = u.Command == command && module == of
		}
		for _, is := range found {
			u.Findings = append(u.Findings, report.Position{Filename: is.Pos.Filename, Line: is.Pos.Line, Column: is.Pos.Column})
		}
		out = append(out, u)
	}
	return out
}

// lastUpdate returns the command in the last of the lines about old findings, and the
// module that it is for. The order is that of writeText.
func (c *comparison) lastUpdate() (module, command string) {
	if n := len(c.unrecorded); n > 0 {
		return c.unrecorded[n-1].module, c.unrecorded[n-1].command
	}
	if n := len(c.intoBuild); n > 0 {
		return c.intoBuild[n-1].module, c.intoBuild[n-1].command
	}
	if n := len(c.raisedGo); n > 0 {
		return c.raisedGo[n-1].module, c.raisedGo[n-1].command
	}
	return "", ""
}

// updateIn returns the golyze baseline update that records these findings of a module
// for a shell in dir, with the --base and --config that it needs, and no others than a
// run with the same targets and rules lists.
func (c *comparison) updateIn(dir, config, base, module string, found []report.Issue) string {
	command := updateFor(c.now.Tags, found)
	if base != "" {
		command += " --base=" + shellArg(base)
	}
	from, to := real(dir), real(module)
	if config != "" {
		at := config
		if elsewhere := baseline.CommandIn(from, to, "") != ""; elsewhere && !filepath.IsAbs(at) {
			at = filepath.Join(from, at)
			if rel, err := filepath.Rel(to, at); err == nil {
				at = rel
			}
		}
		command += " --config " + shellArg(at)
	}
	return baseline.CommandIn(from, to, command+sameScope(from, to, c.options.Named, c.options.Rules))
}

// withoutIgnored takes out the findings in hand-written files that git ignores, of which
// golyze cannot tell whether the change wrote them. It leaves none when git fails.
func (c *comparison) withoutIgnored(found []report.Issue) []report.Issue {
	ignored, err := c.ignoredByHand(filesOf(found))
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(found, func(is report.Issue) bool {
		return slices.ContainsFunc(ignored, func(i changed.Ignored) bool { return i.Path == is.Written().Filename })
	})
}

// filesOf returns the files that findings are written in.
func filesOf(found []report.Issue) []string {
	in := map[string]bool{}
	for _, is := range found {
		in[is.Written().Filename] = true
	}
	return slices.Sorted(maps.Keys(in))
}

// baseToRecord returns the --base with which golyze baseline update records findings
// of a module in code that was not edited since the reference, or "" for the one that
// it takes by itself, and those of the findings that it does not refuse then.
func (c *comparison) baseToRecord(module, rev string, found []report.Issue) (string, []report.Issue) {
	repo, ref, err := openForBase(module, "")
	switch {
	case repo == nil || repo.Root != c.repo.Root:
		return "", nil // a submodule, whose changes this repository does not know
	case err == nil && ref.Commit == c.reference.Commit:
		return "", found
	case rev == "":
		// In a cherry-pick, the command compares with HEAD, and so would also record
		// what the commits of the branch wrote.
		return "", nil
	case err != nil || !repo.IsAncestor(ref, c.reference):
		return rev, found
	}
	// With --new=HEAD, the commits of the branch can have written the code. A --base
	// of HEAD would record what is wrong in them.
	diff, err := repo.Diff(ref)
	if err != nil {
		return "", nil
	}
	edits, err := repo.Edits(ref, diff, func(_ string, data []byte) []byte { return data })
	if err != nil {
		return "", nil
	}
	edits.Checked = func(string) bool { return true } // the command refuses no others
	return "", slices.DeleteFunc(found, edits.Wrote)
}

// placesOf lists the lines of findings, the first ones when there are many.
func placesOf(found []report.Position, rel func(string) string) string {
	const most = 3
	var places []string
	for _, p := range found {
		if at := fmt.Sprintf("%s:%d", escape.Text(rel(p.Filename)), p.Line); !slices.Contains(places, at) {
			places = append(places, at)
		}
	}
	if n := len(places); n > most+1 {
		places = append(places[:most], fmt.Sprintf("%d more places", n-most))
	}
	return strings.Join(places, ", ")
}

// writeUnedited says which findings are in code that the change did not edit, and how
// to record them.
func writeUnedited(w io.Writer, unedited []uneditedCode, rel func(string) string) {
	for _, u := range unedited {
		n, are, them, findings := len(u.Findings), "are", "them", "existing findings"
		if n == 1 {
			are, them, findings = "is", "it", "an existing finding"
		}
		how := fmt.Sprintf("to accept %s as %s instead, run this and commit the files that it changes: %s", them, findings, escape.Text(u.Command))
		if u.named {
			how = "the same command records " + them + " too"
		}
		fmt.Fprintf(w, "%s %s in code that this change did not edit (%s): fix %s if you can; %s\n", count(n, "finding"), are, placesOf(u.Findings, rel), them, how)
	}
}
