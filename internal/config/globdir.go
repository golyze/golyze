package config

import (
	"cmp"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/lettercase"
	modules "github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/rename"
)

// globDir is the directory that the globs of a file are relative to. A directory has
// several paths when it or one above it is also reached through a symbolic link, so it
// and the files are compared by where they are without links.
type globDir struct {
	path string
	// given is true for the directory of the file that no other extends. That of
	// --config can be about files elsewhere.
	given bool

	mu     sync.Mutex
	reals  map[string]string
	places map[string]place
	// inside has, by directory of linted files, whether path is a subdirectory of its
	// repository or of theirs.
	inside map[string]bool
}

// place is where a directory is for the globs.
type place struct {
	path string // from the directory of the globs
	// below is true for one in the directory of the globs, also by a link there that
	// leads out of it.
	below bool
}

// relPath is the path of a file from the directory of globs, with slashes.
type relPath struct {
	path string
	// outside is true when only a glob that starts with ../ is about the file.
	outside bool
}

// match reports whether the glob matches. The ".." of a path outside would else match
// a leading ** or *.
func (p relPath) match(g Glob) bool {
	return (g.up || !p.outside) && g.re.MatchString(p.path)
}

func (d *globDir) rel(file string) relPath {
	if d == nil {
		return relPath{path: filepath.ToSlash(file)}
	}
	dir, name := filepath.Split(file)
	dir = filepath.Clean(dir)
	at, outside := d.at(dir)
	return relPath{path.Join(at.path, name), outside}
}

// at returns the place of a directory, and relPath.outside for the files in it. The globs
// of a given directory are about files anywhere, unless it is a part of the repository.
func (d *globDir) at(dir string) (at place, outside bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	at = d.place(dir)
	return at, !at.below && (!d.given || d.subdirectory(dir))
}

// everywhere reports whether the globs are about every file of a run in dir.
func (d *globDir) everywhere(dir string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.given && !d.subdirectory(dir)
}

// subdirectory is called with mu held. It reports whether the directory of the globs is
// below the root of its repository, or of that of linted files in dir. It can be a
// repository of its own there, such as a submodule.
func (d *globDir) subdirectory(dir string) bool {
	inside, ok := d.inside[dir]
	if !ok {
		here := d.real(d.path)
		inside = holds(Repository(here), here) || holds(Repository(dir), here)
		if d.inside == nil {
			d.inside = map[string]bool{}
		}
		d.inside[dir] = inside
	}
	return inside
}

// holds reports whether sub is below dir.
func holds(dir, sub string) bool {
	rel, err := filepath.Rel(dir, sub)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

// place is called with mu held. A link that leads out of the directory of the globs
// keeps its name, since its files are linted by the configuration there, and no other
// path from there would mean them.
func (d *globDir) place(dir string) place {
	if at, ok := d.places[dir]; ok {
		return at
	}
	rel, err := filepath.Rel(d.real(d.path), d.real(dir))
	if err != nil {
		rel = dir
	}
	at := place{filepath.ToSlash(rel), filepath.IsLocal(rel)}
	if parent := filepath.Dir(dir); !at.below && parent != dir {
		if above := d.place(parent); above.below {
			at = place{path.Join(above.path, filepath.Base(dir)), true}
		}
	}
	if d.places == nil {
		d.places = map[string]place{}
	}
	d.places[dir] = at
	return at
}

// real is called with mu held. It returns a directory without symbolic links, also one
// that is gone, and looks at each name once: a repository that is entered through a link
// has all of its directories below that.
func (d *globDir) real(dir string) string {
	if real, ok := d.reals[dir]; ok {
		return real
	}
	real := dir
	if parent := filepath.Dir(dir); parent != dir {
		real = filepath.Join(d.real(parent), filepath.Base(dir))
		if isLink(dir) {
			if to, err := filepath.EvalSymlinks(dir); err == nil {
				real = lettercase.OnDisk(to)
			}
		}
	}
	if d.reals == nil {
		d.reals = map[string]string{}
	}
	d.reals[dir] = real
	return real
}

// renamed returns the glob to write for one whose directory no file is found by, as
// it goes through a link to a directory with a path of its own, or out and in again.
func (d *globDir) renamed(glob string) (dir, is, write string, ok bool) {
	if glob == "" {
		return "", "", "", false
	}
	names := strings.Split(strings.TrimSuffix(glob, "/"), "/")
	n := slices.IndexFunc(names, func(name string) bool { return strings.ContainsAny(name, "*?") })
	if n < 0 {
		n = len(names)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for ; n > 0; n-- {
		at := filepath.Join(d.real(d.path), filepath.Join(names[:n]...))
		if fi, err := os.Stat(at); err != nil || !fi.IsDir() {
			continue // a file has the name of a link to it
		}
		dir, is = path.Join(names[:n]...), d.place(at).path
		if write = path.Join(append([]string{is}, names[n:]...)...); write == "." {
			write = "**"
		}
		return dir, is, write, is != dir
	}
	return "", "", "", false
}

// Repository returns the git repository that a directory is in, without symbolic
// links. Without one it is the module, and without that the directory.
func Repository(dir string) string {
	dir = RealDir(dir)
	if top, err := rename.Top(dir); err == nil {
		return top
	}
	return cmp.Or(modules.ModuleRoot(dir), dir)
}

// View is what globs relative to Dir know of a directory of files beside the two
// paths: Rel leads from one to the other, and Outside is relPath.outside for the files.
// Links and, for a Given one, the root of the repository decide them, so they can change
// while no file does.
type View struct {
	Dir, Files, Rel string
	Given, Outside  bool
}

// Holds reports whether Rel and Outside are still the same.
func (v View) Holds() bool { return v.To(v.Files) == v }

// To returns the view of the files in another directory, as links are now.
func (v View) To(files string) View { return (&globDir{path: v.Dir, given: v.Given}).view(files) }

// Implies reports whether the files in dir, below v.Files, have the place that those
// have, but for the way to dir. A link in between gives them another.
func (v View) Implies(of View) bool {
	way, err := filepath.Rel(v.Files, of.Files)
	return err == nil && filepath.IsLocal(way) && path.Join(v.Rel, filepath.ToSlash(way)) == of.Rel && v.Outside == of.Outside
}

func (d *globDir) view(files string) View {
	at, outside := d.at(files)
	return View{d.path, files, at.path, d.given, outside}
}

// Views returns how the globs of the configuration see the files in dir and, unless
// module is empty, the go.mod there. It leaves out what the paths alone tell: that the
// files are below the directory of the globs, without a link in between.
func (c *Config) Views(dir, module string) []View {
	files := []string{c.placedDir(dir, false)}
	if module != "" {
		if at := c.placedDir(module, true); at != files[0] {
			files = append(files, at)
		}
	}
	var out []View
	for _, d := range c.globDirs() {
		for _, at := range files {
			v := d.view(at)
			if rel, err := filepath.Rel(d.path, at); err != nil || !filepath.IsLocal(rel) || filepath.ToSlash(rel) != v.Rel {
				out = append(out, v)
			}
		}
	}
	return out
}

func (c *Config) globDirs() []*globDir {
	var out []*globDir
	add := func(d *globDir) {
		if d != nil && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	for _, o := range c.Overrides {
		add(o.dir)
	}
	add(c.ignoresDir)
	return out
}
