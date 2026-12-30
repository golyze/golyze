package config

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	modules "github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
)

// Unmatched is a glob that matches no file, as it looks only below the directory of the
// file that it is written in.
type Unmatched struct {
	Glob
	// Write is the glob for such files outside that directory.
	Write string
	// Anywhere is the glob for such files in every directory, or empty in a file whose
	// globs are only about those below it.
	Anywhere string
}

// Unmatched lists such globs in the configurations at paths and in the files that they
// extend, each once. dirs are the directories of the linted files.
//
// A glob that starts with ../ is not among them, as only a walk of the repository could
// tell. Nor is one of a file above the linted ones: it is about them already, and one
// that several modules share need not match in each. For a file of --config outside the
// repository, see misplaced.
func (l *Lookup) Unmatched(paths, dirs []string) []Unmatched {
	type in struct{ dir, glob string }
	none := map[in]bool{}
	var out []Unmatched
	add := func(n Unmatched) {
		if !slices.ContainsFunc(out, func(u Unmatched) bool { return u.Source == n.Source && u.Line == n.Line && u.Pattern == n.Pattern }) {
			out = append(out, n)
		}
	}
	for _, p := range paths {
		c, err := l.File(p)
		if err != nil {
			continue // the run has reported it
		}
		from := []string{c.Dir}
		if l.every != nil {
			from = dirs
		}
		if len(from) == 0 {
			continue
		}
		for _, d := range c.globDirs() {
			if slices.ContainsFunc(from, func(dir string) bool { _, outside := d.at(dir); return !outside }) {
				if l.every != nil {
					for _, u := range c.misplaced(d, dirs) {
						add(u)
					}
				}
				continue
			}
			globs := c.onlyBelow(d)
			var ask []Glob
			for _, g := range globs {
				if _, known := none[in{d.path, g.clean}]; !known {
					ask = append(ask, g)
				}
			}
			left := d.unmatched(ask)
			for _, g := range ask {
				none[in{d.path, g.clean}] = slices.ContainsFunc(left, func(l Glob) bool { return l.clean == g.clean })
			}
			for _, g := range globs {
				if none[in{d.path, g.clean}] {
					to := c.Dir
					if l.every != nil {
						to = Repository(dirs[0])
					}
					add(Unmatched{Glob: g, Write: d.outward(g, to)})
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Unmatched) int {
		if a.Source != b.Source {
			return strings.Compare(a.Source, b.Source)
		}
		return a.Line - b.Line
	})
	return out
}

// misplaced returns the globs of a file outside the repository that are about no linted
// file, but would be if the file were at the root of the repository or of the module: a
// copy of the configuration there reads the same and turns nothing on.
//
// Any other glob can be meant for another repository that shares the file, and so can one
// of a file above the repository when the directory it starts with is there.
func (c *Config) misplaced(d *globDir, dirs []string) []Unmatched {
	d.mu.Lock()
	here := d.real()
	d.mu.Unlock()
	files := sync.OnceValue(func() []string { return lintedFiles(dirs) })
	var out []Unmatched
	for _, globs := range c.lists(d) {
		for _, g := range globs {
			if g.clean == "" || g.up || strings.HasPrefix(g.clean, "**") {
				continue
			}
			root := d.meant(g, globs, files(), here)
			if root == "" || pathname.Within(here, root) && g.starts(here) {
				continue
			}
			anywhere := "**/" + g.clean
			if g.Negate {
				anywhere = "!" + anywhere
			}
			out = append(out, Unmatched{Glob: g, Write: d.outward(g, root), Anywhere: anywhere})
		}
	}
	return out
}

// meant returns the root of the repository or of the module from which the glob, one of
// globs, matches one of the files, or "" when there is none or the glob matches a file as
// it is. here is the directory of the globs without links.
func (d *globDir) meant(g Glob, globs []Glob, files []string, here string) string {
	// Looking at links and roots takes long for each file of a large repository.
	near, err := globRegexp("**/" + g.clean)
	if err != nil {
		return ""
	}
	first, err := g.first()
	if err != nil {
		return ""
	}
	found := ""
	for _, file := range files {
		// Only one such as */api/** matches the path of a file elsewhere.
		if found != "" && !first.MatchString("..") {
			return found
		}
		if !near.MatchString(filepath.ToSlash(file)) {
			continue
		}
		at := d.rel(file)
		if at.match(g) {
			return ""
		}
		// Where another glob of the list does it, nobody misses this one.
		if found != "" || matchAny(globs, at) != g.Negate {
			continue
		}
		dir, name := pathname.Real(filepath.Dir(file)), filepath.Base(file)
		repo := Repository(dir)
		if pathname.Within(repo, here) {
			continue
		}
		for _, root := range []string{repo, modules.ModuleRoot(dir)} {
			if rel, err := filepath.Rel(root, filepath.Join(dir, name)); err == nil && found == "" && g.re.MatchString(filepath.ToSlash(rel)) {
				found = root
			}
		}
	}
	return found
}

// lintedFiles returns the files in dirs that rules can be about, and the go.mod files of
// their modules.
func lintedFiles(dirs []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, dir := range slices.Compact(slices.Sorted(slices.Values(dirs))) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue // the run has read it
		}
		for _, e := range entries {
			if ext := path.Ext(e.Name()); ext == ".go" || ext == ".s" {
				out = append(out, filepath.Join(dir, e.Name()))
			}
		}
		for at := dir; !seen[at]; at = filepath.Dir(at) {
			seen[at] = true
			if modules.IsModuleRoot(at) {
				out = append(out, filepath.Join(at, "go.mod"))
				break
			}
		}
	}
	return out
}

// first matches what the first name of the glob does.
func (g Glob) first() (*regexp.Regexp, error) {
	name, _, _ := strings.Cut(g.clean, "/")
	return globRegexp(name)
}

// starts reports whether dir has something that the first name of the glob matches. It
// looks at nothing below, as a file above the repository can be in the home directory.
func (g Glob) starts(dir string) bool {
	first, err := g.first()
	if err != nil {
		return true
	}
	entries, err := os.ReadDir(dir)
	return err != nil || slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return first.MatchString(e.Name()) })
}

// lists returns the lists of globs that are relative to d.
func (c *Config) lists(d *globDir) [][]Glob {
	var out [][]Glob
	for _, o := range c.Overrides {
		if o.dir == d {
			out = append(out, o.Files)
		}
	}
	if c.ignoresDir == d {
		out = append(out, c.Ignores)
	}
	return out
}

// onlyBelow returns the globs that are relative to d and about no file outside of it. It
// leaves out one whose list also has it with ../, which together are about both.
func (c *Config) onlyBelow(d *globDir) []Glob {
	var out []Glob
	for _, globs := range c.lists(d) {
		for _, g := range globs {
			both := slices.ContainsFunc(globs, func(o Glob) bool {
				return o.up && o.Negate == g.Negate && strings.ReplaceAll(o.clean, "../", "") == g.clean
			})
			if g.clean != "" && !g.up && !both {
				out = append(out, g)
			}
		}
	}
	return out
}

// outward returns the glob for the files outside d that g would match from the
// directory to. A leading ** matches any number of ".." too.
func (d *globDir) outward(g Glob, to string) string {
	way := ".."
	if !strings.HasPrefix(g.clean, "**") {
		at, _ := d.at(to)
		way = at.path
	}
	out := way + "/" + g.clean
	if g.Negate {
		return "!" + out
	}
	return out
}

// unmatched returns the globs that match no file below d, and none when not all of d can
// be read.
func (d *globDir) unmatched(globs []Glob) []Glob {
	if len(globs) == 0 {
		return nil
	}
	left := slices.Clone(globs)
	d.mu.Lock()
	top := d.real()
	d.mu.Unlock()
	err := filepath.WalkDir(top, func(file string, e fs.DirEntry, err error) error {
		if err != nil || file == top {
			return err
		}
		rel, err := filepath.Rel(top, file)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		switch {
		case e.IsDir():
			if !slices.ContainsFunc(left, func(g Glob) bool { return g.reaches(rel) }) {
				return fs.SkipDir
			}
		case e.Type()&fs.ModeSymlink != 0 && isDir(file):
			// ./... does not follow it, but a run can name it.
			left = slices.DeleteFunc(left, func(g Glob) bool { return g.reaches(rel) && g.names(path.Base(rel)) })
		case path.Ext(rel) == ".go" || path.Ext(rel) == ".s" || path.Base(rel) == "go.mod":
			left = slices.DeleteFunc(left, func(g Glob) bool { return g.re.MatchString(rel) && g.reaches(path.Dir(rel)) })
		}
		if len(left) == 0 {
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return nil
	}
	return left
}

// reaches reports whether the glob can be about files that a run lints below dir. Those
// in a directory that ./... leaves out, such as the rules in .golyze, count only for a
// glob that names it.
func (g Glob) reaches(dir string) bool {
	if dir == "." {
		return true
	}
	parts := strings.Split(strings.TrimSuffix(g.clean, "/"), "/")
	fixed := true
	for i, name := range strings.Split(dir, "/") {
		fixed = fixed && i < len(parts) && !strings.ContainsAny(parts[i], "*?")
		if fixed && parts[i] != name || modules.SkippedDir(name) && !g.names(name) {
			return false
		}
	}
	return true
}

// names reports whether a part of the glob is this name, without a wildcard.
func (g Glob) names(name string) bool { return slices.Contains(strings.Split(g.clean, "/"), name) }
