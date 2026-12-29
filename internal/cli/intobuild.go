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
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
)

// conditions are what a change did to how the code before it is judged.
type conditions struct {
	raised *raisedGo
	into   *intoBuild
}

// intoBuild finds the files that a change brought into the build, for lintBefore and
// for the lines about the findings that only show since then.
type intoBuild struct {
	diff *changed.Diff
	now  *engine.Result
	read []string // by the run on the working tree

	*changed.IntoBuild
}

func (b *intoBuild) find(tree *changed.Tree) (err error) {
	b.IntoBuild, err = tree.IntoBuild(b.diff, b.read, func() func(string, []byte) bool { return load.Builds(b.now.Tags) })
	return err
}

// asItWas returns old, the findings without the files in the build, with what was found in
// the files while they were in it, by the names that they had. In other files, a finding
// that shows or goes with the files is one that the change causes or fixes there. Of
// findings that a file and one left out for it have in one declaration it takes the
// greater number: with the sum, a new one there would pass as an old one.
func (b *intoBuild) asItWas(found, old *findings) *findings {
	was := map[string]string{}
	for _, f := range b.Files {
		was[f.As] = f.Was
	}
	rename := func(name *string) {
		if to, ok := was[*name]; ok {
			*name = to
		}
	}
	out := *old
	out.Issues = nil
	for _, is := range found.Issues {
		name := is.Written().Filename
		to, ok := was[name]
		if !ok {
			continue
		}
		if decl, ok := strings.CutSuffix(is.Place.Decl, baseline.FileMark+filepath.Base(name)); ok {
			is.Place.Decl = decl + baseline.FileMark + filepath.Base(to)
		}
		rename(&is.Pos.Filename)
		rename(&is.Source.Filename)
		out.Issues = append(out.Issues, is)
	}
	with := func(old, found []string) []string {
		old = slices.Clone(old)
		for _, name := range found {
			if to, ok := was[name]; ok {
				old = append(old, to)
			}
		}
		return old
	}
	out.Untyped, out.ImportsUntyped = with(old.Untyped, found.Untyped), with(old.ImportsUntyped, found.ImportsUntyped)
	out.Errors = slices.Clone(found.Errors)
	for _, e := range old.Errors {
		if !slices.Contains(out.Errors, e) {
			out.Errors = append(out.Errors, e)
		}
	}
	type key struct {
		place      report.Place
		rule, text string
	}
	of := func(is report.Issue) key { return key{is.Place, is.Rule, is.Text} }
	have := map[key]int{}
	for _, is := range out.Issues {
		have[of(is)]++
	}
	for _, is := range old.Issues {
		if k := of(is); have[k] > 0 && slices.Contains(b.LeftOut, is.Written().Filename) {
			have[k]--
		} else {
			out.Issues = append(out.Issues, is)
		}
	}
	report.Sort(out.Issues)
	return &out
}

// broughtIn has the old findings of a module that only show since files came into the
// build.
type broughtIn struct {
	report.IntoBuild
	module  string
	found   []report.Issue
	command string // the one in Text
}

// shows divides old findings that the code as it was did not show: those that are due to
// the files, by module, and the others, which a raised `go` line shows. It leaves out
// those of the rules that failed on that code.
func (b *intoBuild) shows(repo *changed.Repo, found []report.Issue, raised *raisedGo, failed []string) (out []*broughtIn, others []report.Issue) {
	if len(b.Files) == 0 {
		return nil, found
	}
	files := map[string]string{} // by the name in the repository
	for _, f := range b.Files {
		files[f.Now] = filepath.Join(repo.Root, filepath.FromSlash(f.Now))
	}
	byModule := map[string]*broughtIn{}
	for _, is := range found {
		module, e, ok := b.now.EntryOf(is)
		if !ok {
			continue
		}
		name, _ := repo.Rel(is.Written().Filename)
		file := files[name]
		if file == "" && raised.in(module) {
			others = append(others, is)
			continue
		}
		if slices.Contains(failed, e.Rule) {
			continue
		}
		in := byModule[module]
		if in == nil {
			in = &broughtIn{module: module}
			byModule[module] = in
		}
		in.found = append(in.found, is)
		if file != "" && !slices.Contains(in.Files, file) {
			in.Files = append(in.Files, file)
		}
	}
	for _, module := range slices.Sorted(maps.Keys(byModule)) {
		in := byModule[module]
		if len(in.Files) == 0 {
			// In code that the change moved out of one of them.
			in.Files = slices.Collect(maps.Values(files))
		}
		slices.Sort(in.Files)
		out = append(out, in)
	}
	return out, others
}

// describeIntoBuild completes intoBuild for a run in dir with --config.
func (c *comparison) describeIntoBuild(dir, config string) {
	for _, b := range c.intoBuild {
		b.command = c.updateIn(dir, config, "", b.module, b.found)
		b.Rules, b.Text = inOldCode(c.now, b.found, b.command)
		b.Text = "came into the build, which shows " + b.Text
	}
}

// writeIntoBuild says how many old findings show since files came into the build.
func writeIntoBuild(w io.Writer, brought []*broughtIn, rel func(string) string) {
	const most = 3
	for _, b := range brought {
		var names []string
		for _, f := range b.Files {
			names = append(names, escape.Text(rel(f)))
		}
		if n := len(names); n > most+1 {
			names = append(names[:most], fmt.Sprintf("%d more files", n-most))
		}
		list := names[0]
		if n := len(names); n > 1 {
			list = strings.Join(names[:n-1], ", ") + " and " + names[n-1]
		}
		fmt.Fprintf(w, "%s %s\n", list, escape.Text(b.Text))
	}
}
