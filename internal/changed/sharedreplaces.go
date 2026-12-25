package changed

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

// sharedReplaces starts the lines that shareReplaces adds to a go.work.
const sharedReplaces = "\n// golyze: the modules replace these with the same directories.\n"

// replacement is what a module of the workspace replaces something with.
type replacement struct {
	to    module.Version // with the directory of the tree as the path
	words string         // what the go command compares
}

// shareReplaces adds to the workspace file of the tree what its modules replace
// with the same directory in different words. The go command compares the words
// and refuses such modules, unless the workspace file has the replacement. The
// user's files can have the same absolute path where the function relative
// wrote different ones, for modules at different depths.
func (t *Tree) shareReplaces(in *os.Root) error {
	work := t.goWork()
	data, err := os.ReadFile(work)
	if err != nil {
		return nil // no workspace, or go reports it
	}
	// The tree can have the lines of the run before.
	text, _, _ := bytes.Cut(data, []byte(sharedReplaces))
	f, err := modfile.ParseWork(work, text, nil)
	if err != nil {
		return nil
	}
	has := map[string][]string{} // the versions that the user's text replaces
	for _, r := range f.Replace {
		has[r.Old.Path] = append(has[r.Old.Path], r.Old.Version)
	}
	var mods []map[module.Version]replacement
	names := map[string]bool{}
	for _, dir := range usePaths(f) {
		mod := t.replacements(filepath.Join(t.local(work, dir), "go.mod"))
		mods = append(mods, mod)
		for old := range mod {
			names[old.Path] = true
		}
	}
	added, err := modfile.ParseWork(work, nil, nil)
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		shared := sharedBy(mods, name, has[name])
		for _, version := range slices.Sorted(maps.Keys(shared)) {
			to := shared[version]
			if to.Version == "" {
				// That of a module outside the repository is not linked yet.
				if err := t.linkDir(in, to.Path); err != nil {
					return err
				}
				if to.Path, err = directoryPath(filepath.Dir(work), to.Path); err != nil {
					return err
				}
			}
			if err := added.AddReplace(name, version, to.Path, to.Version); err != nil {
				return err
			}
		}
	}
	if len(added.Replace) > 0 {
		text = slices.Concat(text, []byte(sharedReplaces), modfile.Format(added.Syntax))
	}
	if bytes.Equal(text, data) {
		return nil
	}
	return t.replace(in, work, text)
}

// replacements returns those in a go.mod of the tree, and none for a file with
// an error, which go reports.
func (t *Tree) replacements(file string) map[module.Version]replacement {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	f, err := modfile.Parse(file, data, nil)
	if err != nil {
		return nil
	}
	out := map[module.Version]replacement{}
	for _, r := range f.Replace {
		to, words := r.New, r.New.Path
		if to.Version == "" {
			to.Path = t.local(file, words)
			if r.Old.Version == "" {
				words = local(file, words) // go resolves these before it compares them
			}
		}
		out[r.Old] = replacement{to, words}
	}
	return out
}

// sharedBy returns what the go command replaces each version of a module with,
// when modules replace one with the same directory in different words. Otherwise
// it returns nothing: go accepts the same words, and reports other directories.
// It leaves out has, the versions that the workspace file replaces already.
func sharedBy(mods []map[module.Version]replacement, name string, has []string) map[string]module.Version {
	if slices.Contains(has, "") {
		return nil // for every version
	}
	out := map[string]module.Version{}
	for _, mod := range mods {
		for old := range mod {
			if old.Path == name && !slices.Contains(has, old.Version) {
				out[old.Version] = module.Version{}
			}
		}
	}
	if len(has) > 0 {
		delete(out, "") // go no longer compares these
	}
	reworded := false
	for version := range out {
		var last replacement
		for _, mod := range mods {
			r, ok := mod[module.Version{Path: name, Version: version}]
			if !ok {
				// go lets one for all versions win over the modules before it,
				// without comparing it.
				if r, ok = mod[module.Version{Path: name}]; ok {
					last = r
				}
				continue
			}
			if last.words != "" {
				if r.to != last.to {
					return nil
				}
				reworded = reworded || r.words != last.words
			}
			last = r
		}
		out[version] = last.to
	}
	if !reworded {
		return nil
	}
	if len(out) > 1 {
		// Not needed beside another, as above, and go refuses it for a module
		// of the workspace.
		delete(out, "")
	}
	return out
}
