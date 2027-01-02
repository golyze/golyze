package cli

import (
	"fmt"
	"io"
	"maps"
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
	command escape.Command
	// named: the line above, about old findings of the module, names the same command.
	named bool
}

// findUnedited returns, by module, the findings that the change added in code that it
// did not edit, with the command that records them, also on another system. It leaves
// out each one that the command would not record, or that the change can have written.
func (c *comparison) findUnedited(updates *updateCommands) []uneditedCode {
	if !c.compared {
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
		update := updates.in(module)
		if update.none && !update.elsewhere {
			continue
		}
		found := c.withoutIgnored(in[module])
		if len(found) == 0 {
			continue
		}
		command := update.command(filesOf(found))
		u := uneditedCode{Unedited: report.Unedited{Command: command.Raw()}, command: command}
		if len(out) == 0 {
			of, last := c.lastUpdate()
			u.named = !command.IsZero() && command == last && module == of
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
func (c *comparison) lastUpdate() (module string, command escape.Command) {
	if n := len(c.unrecorded); n > 0 {
		return c.unrecorded[n-1].module, c.unrecorded[n-1].command
	}
	if n := len(c.intoBuild); n > 0 {
		return c.intoBuild[n-1].module, c.intoBuild[n-1].command
	}
	if n := len(c.raisedGo); n > 0 {
		return c.raisedGo[n-1].module, c.raisedGo[n-1].command
	}
	return "", escape.Command{}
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
		how := fmt.Sprintf("to accept %s as %s instead, run this and commit the files that it changes: %s", them, findings, u.command)
		switch {
		case u.command.IsZero():
			how = baseline.RecordsWhenSame(them)
		case u.named:
			how = "the same command records " + them + " too"
		}
		fmt.Fprintf(w, "%s %s in code that this change did not edit (%s): fix %s if you can; %s\n", count(n, "finding"), are, placesOf(u.Findings, rel), them, how)
	}
}
