package engine

import (
	"cmp"
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/third_party/xtools/stdversion"
)

// edited gives a run other text for some files than the ones they have.
//
// The text is in files of a temporary directory, which take the place of the
// originals in the package graph. Handing it to the parser alone would not do:
// Go rules open a file themselves by the name in its positions. Each file keeps
// its absolute path below root.
type edited struct {
	root  string
	files map[string]string // original → the file with its text
}

// newEdited writes the texts. Without any, all methods leave things as they are.
func newEdited(temp string, texts map[string][]byte) (*edited, error) {
	e := &edited{files: map[string]string{}}
	if len(texts) == 0 {
		return e, nil
	}
	//golyze:ignore local/tempdir temp is a directory that the golyze which passed the texts removes
	dir, err := os.MkdirTemp(temp, "golyze-fix-")
	if err != nil {
		return nil, err
	}
	// Positions and configurations are compared by path.
	if e.root, err = filepath.EvalSymlinks(dir); err != nil {
		e.root = dir
	}
	for name, text := range texts {
		at := e.at(name)
		if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
			e.close()
			return nil, err
		}
		if err := os.WriteFile(at, text, 0o600); err != nil {
			e.close()
			return nil, err
		}
		e.files[name] = at
	}
	return e, nil
}

func (e *edited) none() bool { return e.root == "" }

func (e *edited) close() {
	if !e.none() {
		_ = os.RemoveAll(e.root)
	}
}

func (e *edited) at(name string) string {
	return filepath.Join(e.root, strings.TrimPrefix(name, filepath.VolumeName(name)))
}

// wrote reports whether a file is one of those with the texts.
func (e *edited) wrote(name string) bool {
	return !e.none() && strings.HasPrefix(name, e.root+string(filepath.Separator))
}

// original returns the name that a file of the run has outside of it.
func (e *edited) original(name string) string {
	if e.none() {
		return name
	}
	if rest, ok := strings.CutPrefix(name, e.root+string(filepath.Separator)); ok {
		return string(filepath.Separator) + rest
	}
	return name
}

// lookup gives the files the configurations of the originals.
func (e *edited) lookup(l *config.Lookup) *config.Lookup {
	if e.none() {
		return l
	}
	return l.For(func(dir string, _ bool) string { return e.original(dir) }, "")
}

// add returns the edited files too, for a list of what changed since a run.
func (e *edited) add(changed []string) []string {
	for name := range e.files {
		if !slices.Contains(changed, name) {
			changed = append(changed, name)
		}
	}
	return changed
}

// place puts the files in the graph, and returns the packages that have one.
// A file that no package has is an error, unless leaveOut is set, which returns
// its name instead.
func (e *edited) place(g *load.Graph, leaveOut bool) (placed map[*load.Package]bool, leftOut []string, err error) {
	if e.none() {
		return nil, nil, nil
	}
	// cgo changes the lists of files too, in the background.
	if err := g.WaitCgo(); err != nil {
		return nil, nil, err
	}
	left := maps.Clone(e.files)
	dirs := map[string]bool{}
	placed = map[*load.Package]bool{}
	for _, p := range g.Packages {
		// With a replace directive that names the main module, a package of
		// another one has the same files. It must not report about the old
		// text, whose offsets are wrong for the new one.
		if p.Module == nil {
			continue
		}
		if leaveOut {
			// The offsets of what is reported in the file on disk would be
			// wrong for the unsaved text, and a new file is not there to read.
			p.Ignored = slices.DeleteFunc(slices.Clone(p.Ignored), func(name string) bool { return e.files[name] != "" })
		}
		for _, name := range p.Sources {
			if e.files[name] != "" {
				delete(left, name)
				placed[p] = true
			}
		}
		if !placed[p] {
			continue
		}
		b := p.Built()
		b.GoFiles = e.names(b.GoFiles)
		p.SetBuilt(b)
		p.Sources = e.names(p.Sources)
		if !dirs[p.Dir] {
			dirs[p.Dir] = true
			if err := e.surround(p); err != nil {
				return nil, nil, err
			}
		}
	}
	if leaveOut {
		return placed, slices.Sorted(maps.Keys(left)), nil
	}
	// The run would say nothing about the new text of such a file.
	if len(left) > 0 {
		return nil, nil, fmt.Errorf("%s is in no package of the run after its fixes", slices.Min(slices.Collect(maps.Keys(left))))
	}
	return placed, nil, nil
}

func (e *edited) names(files []string) []string {
	out := slices.Clone(files)
	for i, name := range out {
		if at := e.files[name]; at != "" {
			out[i] = at
		}
	}
	return out
}

// surround links what an analyzer can look for around a file: the other files
// of its directory, and the go.mod above it.
func (e *edited) surround(p *load.Package) error {
	entries, err := os.ReadDir(p.Dir)
	// Not there when all files of the package are new.
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	around := []string{filepath.Join(p.Module.Dir, "go.mod")}
	for _, entry := range entries {
		if !entry.IsDir() {
			around = append(around, filepath.Join(p.Dir, entry.Name()))
		}
	}
	for _, name := range around {
		if err := link(name, e.at(name)); err != nil {
			return err
		}
	}
	return nil
}

// link makes a symbolic link where there is nothing yet.
func link(target, at string) error {
	if _, err := os.Lstat(at); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
		return err
	}
	return os.Symlink(target, at)
}

// report names the originals in what a package reports.
func (e *edited) report(found outcome) outcome {
	if e.none() {
		return found
	}
	found.TestMain.Filename = e.original(found.TestMain.Filename)
	found.Issues, found.Suppressed = e.issues(found.Issues), e.issues(found.Suppressed)
	found.Uses, found.Foreign = slices.Clone(found.Uses), slices.Clone(found.Foreign)
	for i := range found.Uses {
		u := &found.Uses[i]
		u.Pos.Filename, u.Place.Dir = e.original(u.Pos.Filename), e.original(u.Place.Dir)
	}
	for i := range found.Foreign {
		c := &found.Foreign[i]
		c.Pos.Filename, c.Place.Dir = e.original(c.Pos.Filename), e.original(c.Place.Dir)
	}
	return found
}

// issues returns a copy of issues that names the originals.
func (e *edited) issues(issues []report.Issue) []report.Issue {
	out := slices.Clone(issues)
	for i := range out {
		is := &out[i]
		is.Pos.Filename, is.Source.Filename, is.Place.Dir = e.original(is.Pos.Filename), e.original(is.Source.Filename), e.original(is.Place.Dir)
		is.Text = strings.ReplaceAll(is.Text, e.root, "")
		if f := is.Fix(); f != nil {
			fix := &report.Fix{Safe: f.Safe, Edits: slices.Clone(f.Edits)}
			for j := range fix.Edits {
				fix.Edits[j].File = e.original(fix.Edits[j].File)
			}
			is.SetFix(fix)
		}
	}
	return out
}

// originals is original for a list of names, which it changes.
func (e *edited) originals(names []string) []string {
	for i, name := range names {
		names[i] = e.original(name)
	}
	return names
}

// read returns the text that the run has for a file.
func (e *edited) read(name string) ([]byte, error) { return os.ReadFile(cmp.Or(e.files[name], name)) }

// newer places the uses of too new standard library symbols in the originals.
func (e *edited) newer(fset *token.FileSet, u *check.Unit) []TypeError {
	if u.Types == nil || u.Info == nil {
		return nil
	}
	var out []TypeError
	stdversion.Newer(u.Types, u.Info, u.Files, func(id *ast.Ident, message string) {
		pos := fset.PositionFor(id.Pos(), false)
		out = append(out, TypeError{File: e.original(pos.Filename), Offset: pos.Offset, Message: message, Newer: true})
	})
	return out
}

// typeErrors places the errors in the originals.
func (e *edited) typeErrors(fset *token.FileSet, errors []types.Error) []TypeError {
	out := make([]TypeError, 0, len(errors))
	for _, err := range errors {
		pos := fset.PositionFor(err.Pos, false)
		out = append(out, TypeError{File: e.original(pos.Filename), Offset: pos.Offset, Message: err.Msg})
	}
	return out
}
