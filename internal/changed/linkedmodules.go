package changed

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
)

// LinkedModule is a module that a go.work names by a symbolic link. go knows its files by
// the path of the link alone, and git by that of the directory that the link leads to.
type LinkedModule struct {
	Link string
	Dir  string // without links
}

// LinkedModules returns those of the go.work that go uses for a run in dir, with the links
// spelled as dir is.
func LinkedModules(dir string) []LinkedModule { return linkedModules(goWork(dir)) }

func linkedModules(work string) []LinkedModule {
	top, modules := workspaceOf(work)
	realTop := sync.OnceValue(func() string { return pathname.Real(top) })
	var out []LinkedModule
	for _, module := range modules {
		// A link above the go.work is in the path of each module.
		below, err := filepath.Rel(top, module)
		if err != nil || filepath.IsLocal(below) && plainBelow(top, below) {
			continue
		}
		if m := (LinkedModule{Link: module, Dir: pathname.Real(module)}); filepath.Join(realTop(), below) != m.Dir {
			out = append(out, m)
		}
	}
	return out
}

// plainBelow reports whether the directory below dir is there and no symbolic link leads
// to it from dir. It asks only for the names after dir: every run in a workspace does so for
// each of its modules, and following their whole paths takes several times as long.
func plainBelow(dir, below string) bool {
	for name := range strings.SplitSeq(below, string(filepath.Separator)) {
		dir = filepath.Join(dir, name)
		if fi, err := os.Lstat(dir); err != nil || fi.Mode()&fs.ModeSymlink != 0 {
			return false
		}
	}
	return true
}

// linkedNames are the modules that the go.work of a working tree names by a link, with
// names from the top of that tree.
type linkedNames []LinkedModule

func linkedNamesIn(top, work string) linkedNames {
	var out linkedNames
	if work == "" {
		return nil
	}
	for _, m := range linkedModules(filepath.Join(pathname.Real(filepath.Dir(work)), filepath.Base(work))) {
		link, ok := relTo(top, m.Link)
		if dir, in := relTo(top, m.Dir); ok && in {
			out = append(out, LinkedModule{link, dir})
		}
	}
	return out
}

func (r *Repo) forGit(name string) string {
	if r.links == nil {
		return name
	}
	return r.links().forGit(name)
}

// forGit returns a name of go's as git has it.
func (l linkedNames) forGit(name string) string {
	for _, m := range l {
		if rest, ok := relTo(m.Link, name); ok {
			return path.Join(m.Dir, rest)
		}
	}
	return name
}

// forGo returns a name of git's in the tree at top as go has it.
func (l linkedNames) forGo(top, name string) string {
	at := func(name string) string { return filepath.Join(top, filepath.FromSlash(name)) }
	for _, m := range l {
		// A module below it has a name of its own.
		if rest, ok := relTo(m.Dir, name); ok && load.ModuleRoot(at(name)) == at(m.Dir) {
			return path.Join(m.Link, rest)
		}
	}
	return name
}

// NameForGo returns the name that go has for a file or directory of the repository by that
// of git, both from the top of the working tree.
func (r *Repo) NameForGo(name string) string {
	if r.links == nil {
		return name
	}
	return r.links().forGo(r.Root, name)
}

// PathForGo is Path as go reports it for a run in the tree.
func (t *Tree) PathForGo(name string) string {
	at := t.Path(name)
	top := t.Path(t.repo.Root)
	if rel, ok := relTo(top, at); ok && t.links != nil {
		return filepath.Join(top, filepath.FromSlash(t.links().forGo(top, rel)))
	}
	return at
}
