package cli

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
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
	diff   *changed.Diff
	now    *engine.Result
	read   []string // by the run on the working tree
	weaker *weakerChange

	*changed.IntoBuild
	// brought are the names in the repository of the files that the change brought into
	// the build, by their constraints, their names or `builds`. With byTags, some are due
	// to `builds`, also when none of these is left. shownBefore sets both.
	brought []string
	byTags  bool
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

// whereTagsBreak returns found, the findings in the code before the change, but with those
// that it had with the tags from before the change for each file whose package does not
// type-check with the tags of now: when it did before, that it does not now is new. lint
// lints that code with other tags, which only such a package needs.
func (b *intoBuild) whereTagsBreak(found *findings, tree *changed.Tree, lint func(tags []string) (*findings, error)) (*findings, error) {
	old := cmp.Or(found.OldGo, found)
	type build struct{ tags, broken, importers []string }
	builds := map[string]*build{}
	of := func(file string) *build {
		tags, other := b.weaker.tagsBefore(filepath.Dir(tree.Original(file)), b.now.Tags)
		if !other {
			return &build{}
		}
		key := strings.Join(tags, ",")
		if builds[key] == nil {
			builds[key] = &build{tags: tags}
		}
		return builds[key]
	}
	for _, file := range union(found.Untyped, old.Untyped) {
		in := of(file)
		in.broken = append(in.broken, file)
	}
	if len(builds) == 0 {
		return found, nil
	}
	for _, file := range union(found.ImportsUntyped, old.ImportsUntyped) {
		in := of(file)
		in.importers = append(in.importers, file)
	}
	for _, key := range slices.Sorted(maps.Keys(builds)) {
		in := builds[key]
		was, err := lint(in.tags)
		if err != nil {
			return nil, err
		}
		merged := *old.withOldFor(was, in.broken).withOldAsWellFor(was, in.importers)
		merged.Errors, merged.Failed = union(old.Errors, was.Errors), union(old.Failed, was.Failed)
		old = &merged
	}
	if found.OldGo == nil {
		return old, nil
	}
	out := *found
	out.OldGo = old
	return &out, nil
}

// shownBefore returns the old findings that a run on the code before the change showed,
// and false when nothing sets them apart from those in before. Since lintBefore judges the
// old code by the `builds` of now, before also has those in files that the tags from before
// the change leave out.
func (b *intoBuild) shownBefore(before *findings, tree *changed.Tree) ([]report.Issue, bool) {
	old, fewer := before.Issues, before.OldGo != nil
	if !fewer && b.weaker.was == nil {
		return old, false // no configuration changed
	}
	had := b.builtBefore(tree)
	if fewer {
		old = before.OldGo.Issues
	}
	var out []report.Issue
	var byTags []string
	for _, is := range old {
		file := is.Written().Filename
		if in, other := had(file); !other || in {
			out = append(out, is)
		} else if !slices.Contains(byTags, file) {
			byTags = append(byTags, file)
		}
	}
	b.brought, b.byTags = nil, len(byTags) > 0
	edited := map[string]bool{} // files whose edited constraint only follows the tags
	for _, f := range b.Files {
		if in, _ := had(f.Was); in {
			edited[f.Was] = true
		} else {
			b.brought = append(b.brought, f.Now)
		}
	}
	for _, is := range before.Issues {
		if edited[is.Written().Filename] {
			out = append(out, is)
		}
	}
	if !b.byTags {
		return out, fewer
	}
	builds := load.Builds(b.now.Tags)
	for _, m := range tree.Now(b.diff, byTags) {
		text, err := os.ReadFile(filepath.Join(b.weaker.repo.Root, filepath.FromSlash(m.File)))
		if err == nil && builds(path.Base(m.File), text) {
			b.brought = append(b.brought, m.File)
		}
	}
	return out, true
}

// builtBefore returns a function that reports whether the build before the change had an
// old file of the tree, and false as other when the change left the tags for it alone.
func (b *intoBuild) builtBefore(tree *changed.Tree) func(file string) (in, other bool) {
	type answer struct{ in, other bool }
	builds := map[string]func(string, []byte) bool{}
	answers := map[string]answer{}
	ask := func(file string) (a answer) {
		tags, other := b.weaker.tagsBefore(filepath.Dir(tree.Original(file)), b.now.Tags)
		if !other {
			return a
		}
		text, err := os.ReadFile(file)
		if err != nil {
			return a
		}
		key := strings.Join(tags, ",")
		if builds[key] == nil {
			builds[key] = load.Builds(tags)
		}
		return answer{builds[key](filepath.Base(file), text), true}
	}
	return func(file string) (in, other bool) {
		a, ok := answers[file]
		if !ok {
			a = ask(file)
			answers[file] = a
		}
		return a.in, a.other
	}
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
	if len(b.brought) == 0 && !b.byTags {
		return nil, found
	}
	files := map[string]string{} // by the name in the repository
	for _, name := range b.brought {
		files[name] = filepath.Join(repo.Root, filepath.FromSlash(name))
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
			// In code that the change moved out of one of them, which can be gone.
			for _, file := range files {
				if isBelow(real(module), file) {
					in.Files = append(in.Files, file)
				}
			}
		}
		if len(in.Files) == 0 {
			in.Files = filesOf(in.found)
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
		b.Text = "came into the build, which shows " + b.Text + orGoTest(b.Rules)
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
