package cli

import (
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/report"
)

// aboutTheMachine reports whether a type error can be one of the machine, which then also
// has it for the code before the change.
func aboutTheMachine(is report.Issue) bool { return is.CgoFailed || is.Undownloaded != "" }

// oncePerModule leaves one error for each module that go could not download, or directory
// that is not there, with the number of packages that need it.
func oncePerModule(issues []report.Issue) []report.Issue {
	packages := map[string]map[string]bool{}
	for _, is := range issues {
		if m := is.Undownloaded; m != "" {
			if packages[m] == nil {
				packages[m] = map[string]bool{}
			}
			packages[m][filepath.Dir(is.Written().Filename)] = true
		}
	}
	if len(packages) == 0 {
		return issues
	}
	said := map[string]bool{}
	var out []report.Issue
	for _, is := range issues {
		if m := is.Undownloaded; m != "" {
			if said[m] {
				continue
			}
			said[m] = true
			need := count(len(packages[m]), "package") + " need"
			if len(packages[m]) == 1 {
				need += "s"
			}
			if modfile.IsDirectoryPath(m) {
				is.AddNote(fmt.Sprintf("go.mod or go.work takes a module from %s, which has no go.mod file, and which %s\nnext: check the module out there, and run golyze again", escape.Text(m), need))
			} else {
				is.AddNote(fmt.Sprintf("go could not download %s, which %s\nnext: run %s, and golyze again once that works", escape.Text(m), need, downloadOf(m)))
			}
		}
		out = append(out, is)
	}
	return out
}

// downloadOf is the command that downloads a module, and says why when it cannot.
func downloadOf(module string) escape.Command {
	return escape.NewCommand("go", "mod", "download").Words(module)
}

// lackingBefore is a package that was not compared because go could not download a module
// that only the code before the change needs.
type lackingBefore struct{ dir, module string }

// lackBefore finds them. Of one whose current code lacks a module too, its error says so.
func (p *comparing) lackBefore() {
	files := map[string][]string{} // by module
	lacking := map[string]string{}
	for _, is := range p.before.Issues {
		if dir := filepath.Dir(is.Written().Filename); is.Undownloaded != "" && !modfile.IsDirectoryPath(is.Undownloaded) && lacking[dir] == "" {
			lacking[dir] = is.Undownloaded
		}
	}
	for _, f := range p.before.Untyped {
		if m := lacking[filepath.Dir(f)]; m != "" {
			files[m] = append(files[m], f)
		}
	}
	for _, module := range slices.Sorted(maps.Keys(files)) {
		for _, m := range p.tree.Now(p.diff, files[module]) {
			p.c.lacking = append(p.c.lacking, lackingBefore{p.spell(filepath.Join(p.repo.Root, filepath.FromSlash(m.Dir))), module})
		}
	}
}

// lackNow returns the directories, by their name in the repository, of the packages that
// do not type-check now because go could not download a module.
func (p *comparing) lackNow() map[string]bool {
	untyped, out := map[string]bool{}, map[string]bool{}
	for _, f := range p.now.Untyped {
		untyped[filepath.Dir(f)] = true
	}
	for _, is := range p.now.Issues {
		if name, ok := p.repo.Rel(is.Written().Filename); ok && is.Undownloaded != "" && untyped[filepath.Dir(is.Written().Filename)] {
			out[path.Dir(name)] = true
		}
	}
	return out
}

// lackedBefore returns the module of lackingBefore for a directory, or "".
func (c *comparison) lackedBefore(dir string) string {
	for _, l := range c.lacking {
		if pathname.Same(l.dir, dir) {
			return l.module
		}
	}
	return ""
}

// notComparedReason says why the package in a directory was not compared.
func (c *comparison) notComparedReason(dir string) string {
	if m := c.lackedBefore(dir); m != "" {
		return fmt.Sprintf("go could not download %s, which it needs at %s; run %s, and golyze again", escape.Text(m), c.reference.Name, downloadOf(m))
	}
	return "does not type-check at " + c.reference.Name
}

// notComparedLines are the lines of the text format about notCompared: one for each package,
// or for each module that go could not download.
func (c *comparison) notComparedLines(name func(string) string) []string {
	var out []string
	lacking := map[string][]string{}
	for _, d := range c.notCompared {
		if m := c.lackedBefore(d); m != "" {
			lacking[m] = append(lacking[m], name(d))
		} else {
			out = append(out, fmt.Sprintf("%s (%s)", name(d), c.notComparedReason(d)))
		}
	}
	for _, m := range slices.Sorted(maps.Keys(lacking)) {
		dirs, more, needs := lacking[m], "", "they need"
		if len(dirs) == 1 {
			needs = "it needs"
		}
		if n := len(dirs) - 3; n > 1 {
			dirs, more = dirs[:3], fmt.Sprintf(" and %d more packages", n)
		}
		out = append(out, fmt.Sprintf("%s%s (go could not download %s, which %s at %s): run %s, and golyze again", strings.Join(dirs, ", "), more, escape.Text(m), needs, c.reference.Name, downloadOf(m)))
	}
	return out
}
