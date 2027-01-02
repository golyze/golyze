package changed

import (
	"bytes"
	"cmp"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/rename"
)

// RenamedRule is a rule of the repository that has a new name since the change and
// detects what it did.
type RenamedRule struct {
	Dir      string // of the rules, absolute
	Old, New string // without "local/"
}

const rulesDir = ".golyze/rules"

// RenamedRules finds the rules of the repository whose analyzers the change gave
// another Name, where it did nothing else to the module of the rules but the same in
// comments, and moving it as a whole. A rule that changed too is not among them: only the baseline can say
// that it is still the same one.
func (r *Repo) RenamedRules(ref Reference, d *Diff) ([]RenamedRule, error) {
	edited := map[string][]string{} // the files, by the directory of the rules
	other := map[string]bool{}      // the directories with more than edited files
	from := map[string]string{}     // where the directory of the rules was
	var names, olds []string
	for _, name := range slices.Sorted(maps.Keys(d.files)) {
		dir, f := rulesOf(name), d.files[name]
		if dir == "" || strings.HasSuffix(name, "_test.go") {
			continue
		}
		was := rulesOf(f.old)
		if was == "" || strings.TrimPrefix(f.old, was) != strings.TrimPrefix(name, dir) || cmp.Or(from[dir], was) != was {
			other[dir] = true
			continue
		}
		from[dir] = was
		switch {
		case f.old != name && len(f.hunks) == 0: // only moved
		case path.Ext(name) == ".go":
			edited[dir], names, olds = append(edited[dir], name), append(names, name), append(olds, f.old)
		default:
			other[dir] = true
		}
	}
	for name := range d.gone {
		other[rulesOf(name)] = true
	}
	if len(names) == 0 {
		return nil, nil
	}
	contents, err := r.contents(ref, olds)
	if err != nil {
		return nil, err
	}
	was, now := map[string][]byte{}, map[string][]byte{}
	for i, name := range names {
		data, err := r.read(name)
		if err != nil {
			return nil, err
		}
		was[name], now[name] = lines(contents[i]), lines(data)
	}
	var out []RenamedRule
	for _, dir := range slices.Sorted(maps.Keys(edited)) {
		if other[dir] {
			continue
		}
		if from[dir] != dir {
			whole, err := r.movedWhole(ref, d, from[dir], dir)
			if err != nil {
				return nil, err
			}
			if !whole {
				continue
			}
		}
		names, taken, same := map[string]string{}, map[string]string{}, true
		for _, name := range edited[dir] {
			text, in, ok := rename.AnalyzersAs(now[name], was[name])
			was[name], same = text, same && ok
			for old, to := range in {
				same = same && cmp.Or(names[old], to) == to && cmp.Or(taken[to], old) == old
				names[old], taken[to] = to, old
			}
		}
		// A comment that still has an old ID is as good as one with the new one, but
		// for an ID that another analyzer has now.
		ids, left := rename.IDs{}, rename.IDs{}
		for old, to := range names {
			if old == to {
				continue
			}
			ids["local/"+old] = "local/" + to
			if taken[old] == "" {
				left["local/"+old] = "local/" + to
			}
		}
		if !same || slices.ContainsFunc(edited[dir], func(name string) bool {
			return !bytes.Equal(rename.Comments(was[name], ids), rename.Comments(now[name], left))
		}) {
			continue
		}
		for _, old := range slices.Sorted(maps.Keys(names)) {
			if to := names[old]; to != old {
				out = append(out, RenamedRule{r.path(dir), old, to})
			}
		}
	}
	return out, nil
}

// movedWhole reports whether the Go files and go.mod files that the directory was
// had at the reference are all in dir now, and dir had none of its own.
func (r *Repo) movedWhole(ref Reference, d *Diff, was, dir string) (bool, error) {
	out, err := r.git(call{}, "--literal-pathspecs", "ls-tree", "-r", "-z", "--name-only", ref.Commit, "--", was, dir)
	if err != nil {
		return false, err
	}
	for name := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		if strings.HasSuffix(name, "_test.go") || path.Ext(name) != ".go" && path.Base(name) != "go.mod" {
			continue
		}
		rel, ok := strings.CutPrefix(name, was+"/")
		if !ok || d.Old(dir+"/"+rel) != name {
			return false, nil
		}
	}
	return true, nil
}

func (r *Repo) path(name string) string { return filepath.Join(r.Root, filepath.FromSlash(name)) }

// read returns the content of a file in the working tree.
func (r *Repo) read(name string) ([]byte, error) { return load.ReadFile(r.path(name)) }

// rulesOf returns the directory of rules that a file is in, or "".
func rulesOf(name string) string {
	dir, _, ok := strings.Cut("/"+name, "/"+rulesDir+"/")
	if !ok {
		return ""
	}
	return path.Join(strings.TrimPrefix(dir, "/"), rulesDir)
}

// lines returns a text with the line ends that git stores.
func lines(text []byte) []byte { return bytes.ReplaceAll(text, []byte("\r\n"), []byte("\n")) }

// Now returns the name that a file of the reference has in the working tree.
func (d *Diff) Now(old string) string {
	for name, f := range d.files {
		if f.old == old {
			return name
		}
	}
	return old
}
