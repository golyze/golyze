package changed

import (
	"bytes"
	"cmp"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

// sharedReplaces starts the lines that shareReplaces adds to a go.work.
const sharedReplaces = "\n// golyze: the modules replace these with the same directories.\n"

// replacement is what a module of the workspace replaces something with.
type replacement struct {
	to    module.Version // with the directory of the tree as the path
	words string         // what the go command compares
	// vendored is what the go command expects in vendor/modules.txt.
	vendored string
}

// replacements are those of one file.
type replacements map[module.Version]replacement

// find returns what the file replaces a version of a module with.
func (r replacements) find(old module.Version) (replacement, bool) {
	if to, ok := r[old]; ok {
		return to, true
	}
	to, ok := r[module.Version{Path: old.Path}]
	return to, ok
}

// workspaceReplaces are the replacements of a workspace, or of the only module
// without one.
type workspaceReplaces struct {
	work replacements   // of the go.work, which come first
	mods []replacements // of the go.mod files, in the order of the go.work
	// added are those of the go.work that only end a comparison. The user's
	// files replace no single version of these modules.
	added []module.Version
}

// find returns what the go command replaces a version of a module with. Of the
// modules it takes the last one.
func (w *workspaceReplaces) find(old module.Version) replacement {
	if w == nil {
		return replacement{}
	}
	if to, ok := w.work.find(old); ok {
		return to
	}
	var last replacement
	for _, mod := range w.mods {
		if to, ok := mod.find(old); ok {
			last = to
		}
	}
	return last
}

// addedLines returns the lines of vendor/modules.txt for added.
func (w *workspaceReplaces) addedLines() string {
	var out strings.Builder
	if w != nil {
		for _, old := range w.added {
			out.WriteString("# " + old.Path + " " + old.Version + " => " + w.work[old].vendored + "\n")
		}
	}
	return out.String()
}

// moduleReplaces returns those that the go command uses for a go.mod of the
// tree without a workspace, in which it expects the words of the file as they
// are.
func (t *Tree) moduleReplaces(mod string) *workspaceReplaces {
	f := parseMod(cmp.Or(modFlag(t.goFlags()), mod))
	return &workspaceReplaces{mods: []replacements{t.replacements(mod, f.Replace, "")}}
}

// shareReplaces adds to the workspace file of the tree what its modules replace
// with the same directory in different words. The go command compares the words
// and refuses such modules, unless the workspace file has the replacement. The
// user's files can have the same absolute path where the function relative
// wrote different ones, for modules at different depths. It returns nil without
// a workspace.
func (t *Tree) shareReplaces(in *os.Root) (*workspaceReplaces, error) {
	work := t.goWork()
	data, err := os.ReadFile(work)
	if err != nil {
		return nil, nil // no workspace, or go reports it
	}
	// The tree can have the lines of the run before.
	text, _, _ := bytes.Cut(data, []byte(sharedReplaces))
	f, err := modfile.ParseWork(work, text, nil)
	if err != nil {
		return nil, nil
	}
	has := map[string][]string{} // the versions that the user's text replaces
	for _, r := range f.Replace {
		has[r.Old.Path] = append(has[r.Old.Path], r.Old.Version)
	}
	out := &workspaceReplaces{work: t.replacements(work, f.Replace, "")}
	names, used := map[string]bool{}, map[string]bool{}
	for _, dir := range usePaths(f) {
		file := filepath.Join(t.local(work, dir), "go.mod")
		mod := parseMod(file)
		if mod.Module != nil {
			used[mod.Module.Mod.Path] = true
		}
		replaces := t.replacements(file, mod.Replace, filepath.Dir(work))
		out.mods = append(out.mods, replaces)
		for old := range replaces {
			names[old.Path] = true
		}
	}
	added, err := modfile.ParseWork(work, nil, nil)
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		shared := sharedBy(out.mods, name, has[name])
		if to, ok := shared[""]; ok && used[name] {
			// go refuses this one for a module of the workspace, which it does
			// not replace. One version is enough to end the comparison.
			old := module.Version{Path: name, Version: lowest(name)}
			shared = map[string]module.Version{old.Version: to}
			out.added = append(out.added, old)
		}
		for _, version := range slices.Sorted(maps.Keys(shared)) {
			to := shared[version]
			r := replacement{to: to, words: to.Path, vendored: to.Path}
			if to.Version == "" {
				// That of a module outside the repository is not linked yet.
				if err := t.linkDir(in, to.Path); err != nil {
					return nil, err
				}
				if r.vendored, err = directoryPath(filepath.Dir(work), to.Path); err != nil {
					return nil, err
				}
			}
			if err := added.AddReplace(name, version, r.vendored, to.Version); err != nil {
				return nil, err
			}
			out.work[module.Version{Path: name, Version: version}] = r
		}
	}
	if len(added.Replace) > 0 {
		text = slices.Concat(text, []byte(sharedReplaces), modfile.Format(added.Syntax))
	}
	if bytes.Equal(text, data) {
		return out, nil
	}
	return out, t.replace(in, work, text)
}

// lowest returns the lowest release of a module that a file can name.
func lowest(name string) string {
	_, major, _ := module.SplitPathVersion(name)
	return cmp.Or(module.PathMajorPrefix(major), "v0") + ".0.0"
}

// parseMod returns nothing for a file with an error, which go reports.
func parseMod(file string) *modfile.File {
	data, err := os.ReadFile(file)
	if err != nil {
		return &modfile.File{}
	}
	f, err := modfile.Parse(file, data, nil)
	if err != nil {
		return &modfile.File{}
	}
	return f
}

// replacements returns those that a file of the tree has. workDir is where the
// go command lets the paths of a go.mod start for vendor/modules.txt. It is ""
// for a go.work, and without a workspace: go then takes the paths as they are.
func (t *Tree) replacements(file string, replaces []*modfile.Replace, workDir string) replacements {
	out := replacements{}
	for _, r := range replaces {
		to, words := replacement{to: r.New, vendored: r.New.Path}, r.New.Path
		if r.New.Version == "" {
			to.to.Path = t.local(file, words)
			if !filepath.IsAbs(filepath.FromSlash(words)) && workDir != "" {
				if rel, err := directoryPath(workDir, to.to.Path); err == nil {
					to.vendored = rel
				}
			}
			if r.Old.Version == "" {
				words = local(file, words) // go resolves these before it compares them
			}
		}
		to.words = words
		out[r.Old] = to
	}
	return out
}

// sharedBy returns what the go command replaces each version of a module with,
// when modules replace one with the same directory in different words. Otherwise
// it returns nothing: go accepts the same words, and reports other directories.
// It leaves out has, the versions that the workspace file replaces already.
func sharedBy(mods []replacements, name string, has []string) map[string]module.Version {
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
