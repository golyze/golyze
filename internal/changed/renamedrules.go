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

	"github.com/golyze/golyze/internal/detects"
	"github.com/golyze/golyze/internal/rename"
)

// RenamedRule is a rule of the repository that has a new name since the change and
// detects what it did.
type RenamedRule struct {
	Dir      string // of the rules, absolute
	Old, New string // without "local/"
}

const rulesDir = ".golyze/rules"

// RenamedRules finds the rules of the repository that the change gave another name
// and left as they were otherwise. A rule that changed too is not among them: only
// the baseline can say that it is still the same one.
func (r *Repo) RenamedRules(ref Reference, d *Diff) ([]RenamedRule, error) {
	patterns, err := r.renamedPatterns(ref)
	if err != nil {
		return nil, err
	}
	analyzers, err := r.renamedAnalyzers(ref, d)
	return append(patterns, analyzers...), err
}

func (r *Repo) path(name string) string { return filepath.Join(r.Root, filepath.FromSlash(name)) }

// there reports whether the working tree has a file by its exact name.
func (r *Repo) there(name string) bool {
	in, _ := os.ReadDir(r.path(path.Dir(name)))
	return slices.ContainsFunc(in, func(e os.DirEntry) bool { return e.Name() == path.Base(name) })
}

// renamedPatterns pairs the pattern rules that are gone with those that are new.
// Diff has only Go files.
func (r *Repo) renamedPatterns(ref Reference) ([]RenamedRule, error) {
	const files = ":(top,glob)**/" + rulesDir + "/*.yaml"
	out, err := r.git(call{}, "diff-index", "--name-only", "-z", "--no-renames", "--no-relative", "--diff-filter=D", ref.Commit, "--", files)
	if err != nil {
		return nil, err
	}
	// Where names differ only in case, git takes the new file for the old one.
	known, err := r.git(call{}, "ls-files", "-z", "--full-name", "--", files)
	if err != nil {
		return nil, err
	}
	var names []string
	for name := range strings.SplitSeq(string(out)+string(known), "\x00") {
		if name != "" && !slices.Contains(names, name) && !r.there(name) && r.Has(ref, name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil, nil
	}
	contents, err := r.contents(ref, names)
	if err != nil {
		return nil, err
	}
	type rule struct{ dir, hash string }
	gone, added := map[rule][]string{}, map[rule][]string{}
	add := func(to map[rule][]string, name string, data []byte) {
		of := rule{path.Dir(name), detects.Pattern(data)}
		to[of] = append(to[of], strings.TrimSuffix(path.Base(name), ".yaml"))
	}
	var dirs []string
	for i, name := range names {
		add(gone, name, contents[i])
		if !slices.Contains(dirs, path.Dir(name)) {
			dirs = append(dirs, path.Dir(name))
		}
	}
	for _, dir := range dirs {
		files, _ := filepath.Glob(filepath.Join(r.path(dir), "*.yaml"))
		for _, file := range files {
			name := dir + "/" + filepath.Base(file)
			if data, err := os.ReadFile(file); err == nil && !r.Has(ref, name) {
				add(added, name, data)
			}
		}
	}
	var found []RenamedRule
	for of, was := range gone {
		// Of two rules that detect the same, nothing tells which one is which.
		if now := added[of]; len(was) == 1 && len(now) == 1 {
			found = append(found, RenamedRule{r.path(of.dir), was[0], now[0]})
		}
	}
	slices.SortFunc(found, func(a, b RenamedRule) int { return strings.Compare(a.Dir+"\x00"+a.Old, b.Dir+"\x00"+b.Old) })
	return found, nil
}

// rulesOf returns the directory of rules that a file is in, or "".
func rulesOf(name string) string {
	dir, _, ok := strings.Cut("/"+name, "/"+rulesDir+"/")
	if !ok {
		return ""
	}
	return path.Join(strings.TrimPrefix(dir, "/"), rulesDir)
}

// renamedAnalyzers finds the modules of Go rules in which the change gave
// analyzers another Name, and did nothing else but the same in comments.
func (r *Repo) renamedAnalyzers(ref Reference, d *Diff) ([]RenamedRule, error) {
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
			if !leadsBack(names, old) {
				out = append(out, RenamedRule{r.path(dir), old, names[old]})
			}
		}
	}
	return out, nil
}

// leadsBack reports whether a name is as it was, or part of a swap, where each of
// the new IDs is the old one of another rule and nothing has an order. No two names
// become the same one.
func leadsBack(names map[string]string, old string) bool {
	at := names[old]
	for at != "" && at != old {
		at = names[at]
	}
	return at == old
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
