package changed

import (
	"bytes"
	"cmp"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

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
// comments. A rule that changed too is not among them: only the baseline can say
// that it is still the same one.
func (r *Repo) RenamedRules(ref Reference, d *Diff) ([]RenamedRule, error) {
	edited := map[string][]string{} // the files, by the directory of the rules
	other := map[string]bool{}      // the directories with more than edited files
	var names []string
	for _, name := range slices.Sorted(maps.Keys(d.files)) {
		dir := rulesOf(name)
		switch {
		case dir == "" || strings.HasSuffix(name, "_test.go"):
		case d.files[name].old == name && path.Ext(name) == ".go":
			edited[dir], names = append(edited[dir], name), append(names, name)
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
	contents, err := r.contents(ref, names)
	if err != nil {
		return nil, err
	}
	was, now := map[string][]byte{}, map[string][]byte{}
	for i, name := range names {
		data, err := os.ReadFile(r.path(name))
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

func (r *Repo) path(name string) string { return filepath.Join(r.Root, filepath.FromSlash(name)) }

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
