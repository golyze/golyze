package changed

import (
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// moves says where directories were at the reference, as far as the files that
// git takes for renamed tell. Names are as in a Diff.
type moves struct {
	repo *Repo
	diff *Diff
	// from holds, by directory, the one that most of the renamed files in it
	// came from. For one that git did not have, around counts the files below
	// it too.
	from, around map[string]string
	// exists has the directories with a file of git at the reference, hasGo
	// those with a package that did not move away, and hasMod those with a go.mod.
	exists, hasGo, hasMod map[string]bool
}

// movesTo returns the moves between ref and the working tree, which d compares.
func (r *Repo) movesTo(ref Reference, d *Diff) (*moves, error) {
	if d.moves != nil {
		return d.moves, nil
	}
	m := &moves{repo: r, diff: d, from: map[string]string{}, around: map[string]string{}, exists: map[string]bool{".": true}, hasGo: map[string]bool{}, hasMod: map[string]bool{}}
	came, below := map[string]map[string]int{}, map[string]map[string]int{} // directory → where from → files
	count := func(in map[string]map[string]int, to, from string) {
		if in[to] == nil {
			in[to] = map[string]int{}
		}
		in[to][from]++
	}
	left := map[string]bool{} // names that went to another directory
	for name, f := range d.files {
		to, from := path.Dir(name), path.Dir(f.old)
		if f.old != "" && to == from && path.Ext(name) == ".go" {
			m.hasGo[to] = true
		}
		if f.old == "" || to == from {
			continue
		}
		left[f.old] = true
		count(came, to, from)
		// What a and b in new/a/b and old/a/b say of new and old counts too.
		for to != from {
			count(below, to, from)
			if path.Base(to) != path.Base(from) || to == "." || from == "." {
				break
			}
			to, from = path.Dir(to), path.Dir(from)
		}
	}
	if len(came) == 0 {
		d.moves = m
		return m, nil
	}
	// What git has says whether a directory is new. The tree can also have
	// copies from an earlier run there.
	out, err := r.git(call{}, "ls-tree", "-r", "-z", "--name-only", ref.Commit)
	if err != nil {
		return nil, err
	}
	vacated, deleted := map[string]bool{}, map[string]bool{}
	for name := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		dir := path.Dir(name)
		switch {
		case path.Base(name) == "go.mod":
			m.hasMod[dir] = true
		case path.Ext(name) == ".go" && left[name]:
			vacated[dir] = true
		case path.Ext(name) == ".go" && d.gone[name]:
			deleted[dir] = true
		case path.Ext(name) == ".go":
			m.hasGo[dir] = true
		}
		for ; !m.exists[dir]; dir = path.Dir(dir) {
			m.exists[dir] = true
		}
	}
	for dir := range deleted {
		if !vacated[dir] {
			m.hasGo[dir] = true // no sign that the package went anywhere
		}
	}
	most := func(in map[string]map[string]int, out map[string]string) {
		for to, counts := range in {
			best := ""
			for from, n := range counts {
				// Where Go files are left the package did not move, unless they
				// are those of another one that took its place.
				replaced := vacated[from] && !m.hasGo[from] && len(came[from]) > 0
				if !replaced && hasGoFile(filepath.Join(r.Root, from)) {
					continue
				}
				if best == "" || n > counts[best] || n == counts[best] && from < best {
					best = from
				}
			}
			if best != "" {
				out[to] = best
			}
		}
	}
	most(came, m.from)
	most(below, m.around)
	d.moves = m
	return m, nil
}

// module returns the directory that a module of the working tree had before
// the change moved it, or "".
func (m *moves) module(dir string) string {
	mod := path.Join(dir, "go.mod")
	if m.hasMod[dir] || !isFile(filepath.Join(m.repo.Root, mod)) {
		return ""
	}
	if old := m.diff.Old(mod); old != "" && old != mod {
		return path.Dir(old)
	}
	// A short go.mod with another module path is a new file to git.
	if from, ok := m.around[dir]; ok && m.hasMod[from] && !isFile(filepath.Join(m.repo.Root, from, "go.mod")) {
		return from
	}
	return ""
}

// before returns the name that an ignored file had at the reference: its own,
// or one in the directory that its package or module was moved from.
func (m *moves) before(name string) string {
	leaf := path.Dir(name)
	if slices.Contains([]string{".work", ".mod", ".sum"}, path.Ext(name)) && (m.exists[leaf] || isFile(filepath.Join(m.repo.Root, leaf, "go.mod"))) {
		// These belong to a module, which a package can leave behind.
		if from := m.module(leaf); from != "" {
			return path.Join(from, path.Base(name))
		}
		return name
	}
	for dir := leaf; ; dir = path.Dir(dir) {
		from, moved := m.around[dir]
		if own, ok := m.from[dir]; ok && dir == leaf {
			from = own
		}
		if old := m.module(dir); old != "" {
			from, moved = old, true
		} else if m.exists[dir] {
			// What is below a directory that was there can have been there too.
			moved = m.from[dir] != "" && dir == leaf && !m.hasGo[dir]
		}
		if moved {
			rel := name
			if dir != "." {
				rel = strings.TrimPrefix(name, dir+"/")
			}
			return path.Join(from, rel)
		}
		if dir == "." || m.exists[dir] {
			return name
		}
	}
}

// packageMove says what a package of the working tree was at the reference.
type packageMove struct{ oldDir, dir, name string }

// renamedPackages returns the names that packages had at the reference, for
// those that the change renamed. A file that joined a package that was there
// before says nothing about the package's name.
func (t *Tree) renamedPackages(d *Diff) map[packageMove]string {
	out := map[packageMove]string{}
	had := map[string]map[string]bool{}
	for name, f := range d.files {
		if f.old == "" || path.Ext(name) != ".go" {
			continue
		}
		now, _ := packageName(filepath.Join(t.repo.Root, name))
		then, _ := packageName(filepath.Join(t.Path(t.repo.Root), f.old))
		now, then = strings.TrimSuffix(now, "_test"), strings.TrimSuffix(then, "_test")
		if now == "" || then == "" || now == then {
			continue
		}
		was := path.Dir(f.old)
		if had[was] == nil {
			had[was] = t.packagesOfGit(was)
		}
		if had[was][now] {
			continue
		}
		// Of several packages that became one, main is most likely a generator
		// next to the package.
		k := packageMove{was, path.Dir(name), now}
		if other := out[k]; other == "" || other == "main" || then != "main" && then < other {
			out[k] = then
		}
	}
	return out
}

// packagesOfGit returns the names of the packages in a directory at the
// reference, without the files copied from the working tree.
func (t *Tree) packagesOfGit(dir string) map[string]bool {
	out := map[string]bool{}
	in := filepath.Join(t.Path(t.repo.Root), dir)
	entries, _ := os.ReadDir(in)
	for _, e := range entries {
		if _, extra := t.state.Extra[path.Join(dir, e.Name())]; extra || filepath.Ext(e.Name()) != ".go" {
			continue
		}
		name, _ := packageName(filepath.Join(in, e.Name()))
		out[strings.TrimSuffix(name, "_test")] = true
	}
	return out
}

// packageName returns the name in a file's package clause and its offset, or
// "" when it has none.
func packageName(file string) (string, int) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, nil, parser.PackageClauseOnly)
	if err != nil {
		return "", 0
	}
	return f.Name.Name, fset.Position(f.Name.Pos()).Offset
}

// repackage returns the text of a file with another name in its package clause.
func repackage(file, to string) ([]byte, error) {
	src, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	name, at := packageName(file)
	if name == "" || at+len(name) > len(src) {
		return src, nil
	}
	return slices.Concat(src[:at], []byte(to), src[at+len(name):]), nil
}

func hasGoFile(dir string) bool {
	entries, _ := os.ReadDir(dir)
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool { return filepath.Ext(e.Name()) == ".go" })
}

// ModuleBefore returns the directory that a module had at ref, or "" when the
// change did not move it.
func (r *Repo) ModuleBefore(ref Reference, d *Diff, dir string) (string, error) {
	rel, ok := r.Rel(dir)
	if !ok {
		return "", nil
	}
	m, err := r.movesTo(ref, d)
	if err != nil {
		return "", err
	}
	if from := m.module(rel); from != "" {
		return filepath.Join(r.Root, filepath.FromSlash(from)), nil
	}
	return "", nil
}
