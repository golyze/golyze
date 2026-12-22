package engine

import (
	"os"
	"path/filepath"

	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
)

// Targets is what the arguments of a run name, for a caller that lints more
// than that and reports only what the arguments cover.
type Targets struct {
	o Options
	t *targets
	// dirs are the directories of the packages that the patterns match, with
	// symbolic links resolved.
	dirs map[string]bool
	real map[string]string // directory → without symbolic links
}

// ResolveTargets reads o.Patterns.
func ResolveTargets(o Options) *Targets {
	return &Targets{o: o, t: resolveTargets(o.Dir, o.Config, o.Patterns), real: map[string]string{}}
}

// Patterns are the package patterns to load for the targets; none when there
// are no arguments, or only files that are never linted.
func (t *Targets) Patterns() []string { return t.t.patterns }

// Covers reports whether a run of the targets alone would report is, whose
// file must exist.
func (t *Targets) Covers(is report.Issue) (bool, error) {
	if len(t.o.Patterns) == 0 {
		return true, nil
	}
	name := is.Pos.Filename
	if t.t.isNamed(name) {
		return true, nil
	}
	if t.dirs == nil {
		t.dirs = map[string]bool{}
		if len(t.t.whole) > 0 {
			dirs, err := load.Dirs(load.Options{Dir: t.o.Dir, Patterns: t.t.whole, Tags: t.o.Config.Tags})
			if err != nil {
				return false, err
			}
			for _, d := range dirs {
				t.dirs[t.realDir(d)] = true
			}
		}
	}
	// Every package of a module reports on its go.mod.
	if filepath.Base(name) == "go.mod" {
		mod := t.realDir(filepath.Dir(name))
		for dir := range t.dirs {
			if moduleDir(dir) == mod {
				return true, nil
			}
		}
		return false, nil
	}
	dir := t.realDir(filepath.Dir(name))
	if t.dirs[dir] {
		return true, nil
	}
	// An error elsewhere in a named file's package keeps the file from being
	// checked.
	if is.Linter == "typecheck" {
		for _, f := range t.t.files {
			if t.realDir(f.dir) == dir {
				return true, nil
			}
		}
	}
	return false, nil
}

func (t *Targets) realDir(dir string) string {
	r, ok := t.real[dir]
	if !ok {
		var err error
		if r, err = filepath.EvalSymlinks(dir); err != nil {
			r = filepath.Clean(dir)
		}
		t.real[dir] = r
	}
	return r
}

// moduleDir returns the nearest directory with a go.mod, from dir upwards.
func moduleDir(dir string) string {
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
