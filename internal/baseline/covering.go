package baseline

import (
	"os"
	"path/filepath"

	"github.com/golyze/golyze/internal/config"
)

// LookAround finds the records that cover the module besides its own. A record
// covers every directory at and below the one that holds it, whatever go.mod or
// golyze.yaml files lie below, and only the record of a module further down
// narrows it. A record here is one with the summary of a configuration.
//
// So for a module without one, those above cover it, up to the nearest that a
// module has. And one between the module and dirs, the directories of its
// packages, lost its go.mod: nothing else reads it any more.
func (r *Record) LookAround(dirs []string) error {
	r.Around = nil
	seen := map[string]bool{}
	for _, dir := range dirs {
		for ; len(dir) > len(r.root) && !seen[dir]; dir = filepath.Dir(dir) {
			seen[dir] = true
			if _, err := r.around(dir, dir); err != nil {
				return err
			}
		}
	}
	if len(r.summaries) > 0 {
		return nil
	}
	for dir := filepath.Dir(r.root); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		found, err := r.around(dir, dir)
		if err != nil {
			return err
		}
		if found && r.isModule(dir) {
			break
		}
	}
	return nil
}

// Place is a directory with a record, and where to read it.
type Place struct{ Dir, From string }

// TakeAround does what LookAround does, with the records in these places.
func (r *Record) TakeAround(places []Place) error {
	r.Around = nil
	for _, p := range places {
		if !below(r.root, p.Dir) && len(r.summaries) > 0 {
			continue // above a module that has its own
		}
		if _, err := r.around(p.Dir, p.From); err != nil {
			return err
		}
	}
	return nil
}

func below(dir, name string) bool {
	rel, err := filepath.Rel(dir, name)
	return err == nil && filepath.IsLocal(rel)
}

// around adds the record in a directory, if it has the summary of a
// configuration. The directory goes by the name root.
func (r *Record) around(root, from string) (bool, error) {
	in := filepath.Join(from, dirName)
	if _, err := os.Lstat(in); err != nil {
		r.Absent = append(r.Absent, in)
		return false, nil
	}
	a, err := r.load(from)
	if err != nil {
		return false, err
	}
	r.Dirs, r.Files, r.Absent = append(r.Dirs, a.Dirs...), append(r.Files, a.Files...), append(r.Absent, a.Absent...)
	if len(a.summaries) == 0 {
		return false, nil
	}
	a.root = root
	r.Around = append(r.Around, a)
	return true, nil
}

// isModule reports whether a directory has a go.mod, and notes what that
// depends on.
func (r *Record) isModule(dir string) bool {
	path := filepath.Join(dir, "go.mod")
	info, err := os.Stat(path)
	if err == nil {
		var data []byte
		if data, err = os.ReadFile(path); err == nil {
			r.Files = append(r.Files, File{path, info, data})
			return true
		}
	}
	r.Absent = append(r.Absent, path)
	return false
}

// Dir returns the directory that holds the record.
func (r *Record) Dir() string { return r.root }

// AroundDirs lists the directories of Around.
func (r *Record) AroundDirs() []string {
	var out []string
	for _, a := range r.Around {
		out = append(out, a.root)
	}
	return out
}

// LevelAround returns the highest level that a rule has in the records around
// this one, and the directory of the first that has it.
func (r *Record) LevelAround(rule string) (level config.Level, dir string) {
	for _, a := range r.Around {
		if l := a.HighestLevelOf(rule); l > level {
			level, dir = l, a.root
		}
	}
	return level, dir
}

// NearestBefore returns the first record with the summary of a configuration in a
// directory or above it, up to top, or nil, as LoadBefore reads it.
func NearestBefore(dir, top string) (*Record, error) {
	for below(top, dir) {
		r, err := LoadBefore(dir)
		if err != nil || len(r.summaries) > 0 {
			return r, err
		}
		dir = filepath.Dir(dir)
	}
	return nil, nil
}
