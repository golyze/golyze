package config

import (
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	modules "github.com/golyze/golyze/internal/load"
)

// Unmatched is a glob that matches no file, as it looks only below the directory of the
// file that it is written in.
type Unmatched struct {
	Glob
	// Write is the glob for such files outside that directory.
	Write string
}

// Unmatched lists such globs in the configurations at paths and in the files that they
// extend, each once. dirs are the directories of the linted files.
//
// A glob that starts with ../ is not among them, as only a walk of the repository could
// tell. Nor is one of a file above the linted ones: it is about them already, and one
// that several modules share need not match in each.
func (l *Lookup) Unmatched(paths, dirs []string) []Unmatched {
	type in struct{ dir, glob string }
	none := map[in]bool{}
	var out []Unmatched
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
				same := func(u Unmatched) bool {
					return u.Source == g.Source && u.Line == g.Line && u.Pattern == g.Pattern
				}
				if none[in{d.path, g.clean}] && !slices.ContainsFunc(out, same) {
					to := c.Dir
					if l.every != nil {
						to = Repository(dirs[0])
					}
					out = append(out, Unmatched{g, d.outward(g, to)})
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

// onlyBelow returns the globs that are relative to d and about no file outside of it. It
// leaves out one whose list also has it with ../, which together are about both.
func (c *Config) onlyBelow(d *globDir) []Glob {
	var out []Glob
	add := func(globs []Glob) {
		for _, g := range globs {
			both := slices.ContainsFunc(globs, func(o Glob) bool {
				return o.up && o.Negate == g.Negate && strings.ReplaceAll(o.clean, "../", "") == g.clean
			})
			if g.clean != "" && !g.up && !both {
				out = append(out, g)
			}
		}
	}
	for _, o := range c.Overrides {
		if o.dir == d {
			add(o.Files)
		}
	}
	if c.ignoresDir == d {
		add(c.Ignores)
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
