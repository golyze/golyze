package cli

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"os"
	"slices"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/lazyregexp"
	"github.com/golyze/golyze/internal/report"
)

// ignoredFile is a hand-written file that git ignores and that has findings. The
// code before the change has the file as it is now, so each of them seems old.
type ignoredFile struct {
	changed.Ignored
	// findings is the number of them that golyze run reports or, with recorded, that
	// golyze baseline update has just recorded.
	findings int
	recorded bool
}

// reason says why the file is not compared. rel shortens a path.
func (f ignoredFile) reason(rel func(string) string) string {
	which := "its " + count(f.findings, "finding")
	if f.recorded {
		which = "the " + count(f.findings, "finding") + " recorded in it now"
	}
	if f.Repository != "" {
		return fmt.Sprintf("it is in another git repository, %s, which is no submodule of this one, so %s can be new", rel(f.Repository), which)
	}
	return fmt.Sprintf("git ignores it, by the pattern %s in %s:%d, so %s can be new", f.Pattern, rel(f.Source), f.Line, which)
}

// listIgnored is the command that lists the findings of some files, for the directory of
// the run that found them.
func listIgnored(files []ignoredFile, by ranWith) escape.Command {
	command := escape.NewCommand("golyze", "run")
	if files[0].recorded {
		command = escape.NewCommand("golyze", "baseline", "--findings")
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	return by.again(by.dir, paths, command)
}

// splitIgnored takes the findings of hand-written files that git ignores out of the
// existing ones, as far as shows picks them and the baseline has no room for them.
func splitIgnored(ignoredByHand func(files []string) ([]changed.Ignored, error), records *changedBaseline, existing []report.Issue, shows func(report.Issue) bool) (files []ignoredFile, left []report.Issue, err error) {
	in := map[string][]report.Issue{}
	for _, is := range existing {
		if shows(is) && is.Level != "shadow" {
			in[is.Written().Filename] = append(in[is.Written().Filename], is)
		}
	}
	names := make([]string, 0, len(in))
	for name := range in {
		names = append(names, name)
	}
	ignored, err := ignoredByHand(names)
	if err != nil {
		return nil, nil, err
	}
	took := map[report.Issue]bool{}
	for _, i := range ignored {
		var found []report.Issue
		for _, is := range in[i.Path] {
			// The baseline cannot have a type error.
			if _, _, ok := records.now.EntryOf(is); !ok {
				found = append(found, is)
			}
		}
		found = append(found, records.unrecorded(in[i.Path], existing)...)
		if len(found) == 0 {
			continue
		}
		for _, is := range found {
			took[is] = true
		}
		files = append(files, ignoredFile{Ignored: i, findings: len(report.Finish(found))})
	}
	slices.SortFunc(files, func(a, b ignoredFile) int { return cmp.Compare(a.Path, b.Path) })
	return files, slices.DeleteFunc(existing, func(is report.Issue) bool { return took[is] }), nil
}

// newlyIgnored returns the hand-written files that git ignores and of which the records
// get more findings.
func (u *recordUpdate) newlyIgnored() ([]ignoredFile, error) {
	// Nothing more is recorded then.
	if u.change == nil || !u.change.compared {
		return nil, nil
	}
	var files []ignoredFile
	for _, m := range u.modules {
		more, _, _ := m.changes()
		in := map[string][]baseline.Entry{}
		for _, is := range report.Distinct(u.now.Issues) {
			if module, e, ok := u.now.EntryOf(is); ok && module == m.dir && more[e] > 0 {
				in[is.Written().Filename] = append(in[is.Written().Filename], e)
			}
		}
		ignored, err := u.change.ignoredByHand(slices.Collect(maps.Keys(in)))
		if err != nil {
			return nil, err
		}
		for _, i := range ignored {
			n := 0
			for _, e := range in[i.Path] {
				if more[e] > 0 {
					more[e]--
					n++
				}
			}
			if n > 0 {
				files = append(files, ignoredFile{Ignored: i, findings: n, recorded: true})
			}
		}
	}
	slices.SortFunc(files, func(a, b ignoredFile) int { return cmp.Compare(a.Path, b.Path) })
	return files, nil
}

var generatedLine = lazyregexp.New(`(?m)^// Code generated .* DO NOT EDIT\.\r?$`)

// saysGenerated reports whether a file has the header of generated code. Unlike
// report.Processor.IsGenerated it also reads assembly and code that does not parse.
func saysGenerated(file string) bool {
	if report.IsAssembly(file) {
		data, err := os.ReadFile(file)
		return err == nil && generatedLine.Get().Match(data)
	}
	f, _ := parser.ParseFile(token.NewFileSet(), file, nil, parser.PackageClauseOnly|parser.ParseComments)
	return f != nil && ast.IsGenerated(f)
}

// writeIgnoredFiles names the files, with what lists their findings.
func writeIgnoredFiles(w io.Writer, files []ignoredFile, rel func(string) string, by ranWith) {
	// A pattern can cover all the output of a generator that writes no header.
	const most = 3
	for i, f := range files {
		if i == most && len(files) > most+1 {
			more := 0
			for _, f := range files[i:] {
				more += f.findings
			}
			which := "git ignores"
			if slices.ContainsFunc(files[i:], func(f ignoredFile) bool { return f.Repository != "" }) {
				which = "git leaves out"
			}
			fmt.Fprintf(w, "not compared: %d more files that %s, with %s: %s lists them\n", len(files)-i, which, count(more, "finding"), listIgnored(files[i:], by))
			return
		}
		name := rel(f.Path)
		fmt.Fprintf(w, "not compared: %s (%s): see %s\n", escape.Text(name), escape.Text(f.reason(rel)), listIgnored(files[i:i+1], by).Paths(name))
	}
}
