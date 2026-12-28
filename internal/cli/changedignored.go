package cli

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"regexp"
	"slices"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/report"
)

// ignoredFile is a hand-written file that git ignores and that has findings. The
// code before the change has the file as it is now, so each of them seems old.
type ignoredFile struct {
	changed.Ignored
	// findings is the number of them that golyze run reports.
	findings int
}

// reason says why the file is not compared. rel shortens a path.
func (f ignoredFile) reason(rel func(string) string) string {
	return fmt.Sprintf("git ignores it, by the pattern %s in %s:%d, so its %s can be new", f.Pattern, rel(f.Source), f.Line, count(f.findings, "finding"))
}

// splitIgnored takes the findings of hand-written files that git ignores out of the
// existing ones, as far as shows picks them and the baseline has no room for them.
func splitIgnored(tree *changed.Tree, records *changedBaseline, existing []report.Issue, shows func(report.Issue) bool) (files []ignoredFile, left []report.Issue, err error) {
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
	ignored, err := tree.Ignored(names)
	if err != nil {
		return nil, nil, err
	}
	took := map[report.Issue]bool{}
	for _, i := range ignored {
		if saysGenerated(i.Path) {
			continue
		}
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
		files = append(files, ignoredFile{i, len(report.Finish(found))})
	}
	slices.SortFunc(files, func(a, b ignoredFile) int { return cmp.Compare(a.Path, b.Path) })
	return files, slices.DeleteFunc(existing, func(is report.Issue) bool { return took[is] }), nil
}

var generatedLine = regexp.MustCompile(`(?m)^// Code generated .* DO NOT EDIT\.\r?$`)

// saysGenerated reports whether a file has the header of generated code. Unlike
// report.Processor.IsGenerated it also reads assembly and code that does not parse.
func saysGenerated(file string) bool {
	if report.IsAssembly(file) {
		data, err := os.ReadFile(file)
		return err == nil && generatedLine.Match(data)
	}
	f, _ := parser.ParseFile(token.NewFileSet(), file, nil, parser.PackageClauseOnly|parser.ParseComments)
	return f != nil && ast.IsGenerated(f)
}

// writeIgnoredFiles names the files, with what lists their findings.
func writeIgnoredFiles(w io.Writer, files []ignoredFile, rel func(string) string) {
	// A pattern can cover all the output of a generator that writes no header.
	const most = 3
	for i, f := range files {
		if i == most && len(files) > most+1 {
			more := 0
			for _, f := range files[i:] {
				more += f.findings
			}
			fmt.Fprintf(w, "not compared: %d more files that git ignores, with %s: golyze run lists them\n", len(files)-i, count(more, "finding"))
			return
		}
		name := rel(f.Path)
		fmt.Fprintf(w, "not compared: %s (%s): see golyze run %s\n", escape.Text(name), escape.Text(f.reason(rel)), escape.Text(shellArg(name)))
	}
}

// plainArg matches a path that a shell takes as it is.
var plainArg = regexp.MustCompile(`^[\w./][\w./-]*$`)

// shellArg quotes an argument for a POSIX shell where that is needed.
func shellArg(s string) string {
	if plainArg.MatchString(s) {
		return s
	}
	return baseline.ShellQuote(s)
}
