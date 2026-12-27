package config

import (
	"cmp"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"

	modules "github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/rename"
)

// globDir is the directory that the globs of a file are relative to.
//
// A directory has several paths when it or one above it is also reached through a
// link, and --config can name another one than the paths of the linted files start
// with. A file that is not below the directory by its path is therefore compared by
// where both are in the repository.
type globDir struct {
	path string

	mu sync.Mutex
	// root is the root of the repository, found when a file is not below path.
	root fs.FileInfo
	// inRoot has, by directory, the path from the root, or "" outside of it.
	inRoot map[string]string
	// around has, by directory of linted files, whether path is below the root of
	// their repository.
	around map[string]bool
}

func newGlobDir(path string) *globDir { return &globDir{path: path} }

// relPaths are the paths of a file from the directory of globs, with slashes.
type relPaths struct {
	spelled string
	// inRepository is "" when it is the same or there is none.
	inRepository string
	// outside is true when the file is not below the directory of the globs and
	// that directory is below the root of the repository of either.
	outside bool
}

// match reports whether the glob matches. Only a glob that starts with ../ leaves a
// subdirectory, as the ".." of a path would else match a leading ** or *. Of a file
// with a place in the repository, only such a glob sees the spelled path too, as it
// can name the link: `**/build/**` is not about a link in a directory build.
func (p relPaths) match(g Glob) bool {
	if p.outside && !g.up {
		return false
	}
	if p.inRepository == "" {
		return g.re.MatchString(p.spelled)
	}
	return g.re.MatchString(p.inRepository) || g.up && g.re.MatchString(p.spelled)
}

func (d *globDir) rel(file string) relPaths {
	if d == nil {
		return relPaths{spelled: filepath.ToSlash(file)}
	}
	rel, err := filepath.Rel(d.path, file)
	if err != nil {
		return relPaths{spelled: filepath.ToSlash(file)}
	}
	paths := relPaths{spelled: filepath.ToSlash(rel)}
	if !filepath.IsLocal(rel) {
		dir, name := filepath.Split(file)
		if across, ok := d.across(filepath.Clean(dir)); ok {
			if in := filepath.ToSlash(filepath.Join(across, name)); in != paths.spelled {
				paths.inRepository = in
			}
		}
		paths.outside = !filepath.IsLocal(cmp.Or(paths.inRepository, paths.spelled)) && (d.belowRoot() || d.belowRootOf(filepath.Dir(file)))
	}
	return paths
}

// belowRoot reports whether the directory of the globs is a subdirectory of its
// repository.
func (d *globDir) belowRoot() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.findRoot()
	from := d.fromRoot(d.path)
	return from != "" && from != "."
}

// belowRootOf reports whether the directory of the globs is a subdirectory of the
// repository of linted files, given by their directory. It can be a repository of its
// own there, such as a submodule.
func (d *globDir) belowRootOf(files string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	below, ok := d.around[files]
	if !ok {
		rel, err := filepath.Rel(Repository(files), RealDir(d.path))
		below = err == nil && rel != "." && filepath.IsLocal(rel)
		if d.around == nil {
			d.around = map[string]bool{}
		}
		d.around[files] = below
	}
	return below
}

// findRoot is called with mu held.
func (d *globDir) findRoot() {
	if d.inRoot == nil {
		d.inRoot = map[string]string{}
		d.root, _ = os.Lstat(Repository(d.path))
	}
}

// across returns the path to dir when both are in the repository.
func (d *globDir) across(dir string) (string, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.findRoot()
	from, to := d.fromRoot(d.path), d.fromRoot(dir)
	if from == "" || to == "" {
		return "", false
	}
	rel, err := filepath.Rel(from, to)
	return rel, err == nil
}

// fromRoot goes down from the top. Resolving all links of dir at once would give a
// link in the repository the name of the directory that it leads to, while globs
// match the names that files are reported with.
func (d *globDir) fromRoot(dir string) string {
	if rel, ok := d.inRoot[dir]; ok {
		return rel
	}
	rel := ""
	if parent := filepath.Dir(dir); parent != dir {
		if above := d.fromRoot(parent); above != "" {
			rel = filepath.Join(above, filepath.Base(dir))
		}
	}
	if rel == "" && d.root != nil {
		fi, err := os.Lstat(dir)
		switch {
		case err != nil:
		case os.SameFile(fi, d.root):
			rel = "."
		case fi.Mode()&fs.ModeSymlink != 0:
			if real, err := filepath.EvalSymlinks(dir); err == nil {
				rel = d.fromRoot(real)
			}
		}
	}
	d.inRoot[dir] = rel
	return rel
}

// RealDir returns a directory without symbolic links, whose own parents ".." means.
func RealDir(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return dir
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
// paths. Rel leads from one to the other in the repository, and is "" when one is
// outside. Links and the root of the repository decide it, so it can change while no
// file does. Outside is relPaths.outside for the files.
type View struct {
	Dir, Files, Rel string
	Outside         bool
}

// Holds reports whether Rel and Outside are still the same.
func (v View) Holds() bool { return v.To(v.Files) == v }

// To returns the view of the files in another directory, as links are now.
func (v View) To(files string) View { return newGlobDir(v.Dir).view(files) }

func (d *globDir) view(files string) View {
	rel, _ := d.across(files)
	return View{d.path, files, filepath.ToSlash(rel), d.rel(filepath.Join(files, "a.go")).outside}
}

// Views returns how the globs of the configuration see the files in dir and, unless
// module is empty, the go.mod there. It leaves out what a path alone tells: that
// the files are below the directory of the globs.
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
			if rel, err := filepath.Rel(d.path, at); err != nil || !filepath.IsLocal(rel) {
				out = append(out, d.view(at))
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
