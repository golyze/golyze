package changed

import (
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/load"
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
	// to holds, by the directory of a package that moved, where it is now.
	to map[string]string
	// exists has the directories with a file of git at the reference, hasGo
	// those with a package that did not move away, and hasMod those with a go.mod.
	exists, hasGo, hasMod map[string]bool
}

// movesTo returns the moves between ref and the working tree, which d compares.
func (r *Repo) movesTo(ref Reference, d *Diff) (*moves, error) {
	if d.moves != nil {
		return d.moves, nil
	}
	m := &moves{repo: r, diff: d, from: map[string]string{}, around: map[string]string{}, to: map[string]string{}, exists: map[string]bool{".": true}, hasGo: map[string]bool{}, hasMod: map[string]bool{}}
	came, below := map[string]map[string]int{}, map[string]map[string]int{}     // directory → where from → files
	went, wentBelow := map[string]map[string]int{}, map[string]map[string]int{} // directory → where to → files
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
		if path.Ext(name) == ".go" {
			count(went, from, to)
		}
		// What a and b in new/a/b and old/a/b say of new and old counts too.
		for to != from {
			count(below, to, from)
			count(wentBelow, from, to)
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
	vacated, deleted, packages := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for name := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		dir := path.Dir(name)
		if path.Ext(name) == ".go" {
			packages[dir] = true
		}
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
	// Where Go files are left the package did not move, unless they are those of
	// another one that took its place.
	stayed := func(from string) bool {
		replaced := vacated[from] && !m.hasGo[from] && len(came[from]) > 0
		return !replaced && hasGoFile(filepath.Join(r.Root, from))
	}
	most := func(in map[string]map[string]int, out map[string]string) {
		for to, counts := range in {
			best := ""
			for from, n := range counts {
				if stayed(from) {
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
	where := func(in map[string]map[string]int, out map[string]string, still func(string) bool) {
		for from, counts := range in {
			if still(from) {
				continue
			}
			out[from] = mostOf(counts)
		}
	}
	where(went, m.to, stayed)
	whole := map[string]string{} // directory that is gone → where most below it went
	where(wentBelow, whole, func(from string) bool {
		_, err := os.Stat(filepath.Join(r.Root, from))
		return err == nil
	})
	// Of a package that git does not take for moved, its directory tells.
	for dir := range packages {
		if m.to[dir] != "" || hasGoFile(filepath.Join(r.Root, dir)) {
			continue
		}
		for from := dir; from != "."; from = path.Dir(from) {
			if to := whole[from]; to != "" {
				if to = path.Join(to, strings.TrimPrefix(dir, from)); hasGoFile(filepath.Join(r.Root, to)) {
					m.to[dir] = to
				}
				break
			}
		}
	}
	d.moves = m
	return m, nil
}

// toLinted returns m.to without what went where golyze does not lint, such as a copy in
// testdata: every rule can be off there, and then the rest of the package would have had
// no findings before the change.
func (m *moves) toLinted(lints func(name string) bool) map[string]string {
	went := map[string]map[string]int{}
	for name, f := range m.diff.files {
		from, to := path.Dir(f.old), path.Dir(name)
		if f.old == "" || from == to || path.Ext(name) != ".go" || m.to[from] == "" {
			continue
		}
		if went[from] == nil {
			went[from] = map[string]int{}
		}
		if lints(name) {
			went[from][to]++
		}
	}
	out := maps.Clone(m.to) // also those of which git takes no file for moved
	for from, counts := range went {
		if to := mostOf(counts); to != "" {
			out[from] = to
		} else {
			delete(out, from)
		}
	}
	return out
}

// mostOf returns the directory with the most files, the first by name of several, or "".
func mostOf(counts map[string]int) string {
	best := ""
	for dir, n := range counts {
		if best == "" || n > counts[best] || n == counts[best] && dir < best {
			best = dir
		}
	}
	return best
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

// Places says where directories of the state at a reference are now, by absolute
// names without symbolic links: those whose package moved, and those whose
// go.mod did, which a package can leave behind.
type Places struct {
	Packages, Modules map[string]string
	// OldIDs are those of config.Lookup.WithOldIDs.
	OldIDs map[string]map[string]string
}

// PlacesNow returns the directories that the change moved. d is the difference
// between ref and the working tree. With lints, which takes a name in the working tree,
// a package is where most of those of its Go files went that golyze lints there.
func (r *Repo) PlacesNow(ref Reference, d *Diff, lints func(name string) bool) (*Places, error) {
	m, err := r.movesTo(ref, d)
	if err != nil {
		return nil, err
	}
	to := m.to
	if lints != nil {
		to = m.toLinted(lints)
	}
	abs := func(name string) string { return filepath.Join(r.Root, filepath.FromSlash(name)) }
	all := func(moved map[string]string) map[string]string {
		out := map[string]string{}
		for from, to := range moved {
			out[abs(from)] = abs(to)
		}
		return out
	}
	// What git says of a go.mod itself goes before what its directory tells.
	var renamed, others []string
	for name, f := range d.files {
		if path.Base(name) == "go.mod" && f.old != "" {
			renamed = append(renamed, path.Dir(name))
		}
	}
	for dir := range m.around {
		others = append(others, dir)
	}
	slices.Sort(renamed)
	slices.Sort(others)
	modules := map[string]string{}
	for _, dir := range slices.Concat(renamed, others) {
		if from := m.module(dir); from != "" && modules[from] == "" {
			modules[from] = dir
		}
	}
	return &Places{Packages: all(to), Modules: all(modules)}, nil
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
	for _, file := range load.GoFilesIn(filepath.Join(t.Path(t.repo.Root), dir)) {
		if _, extra := t.state.Extra[path.Join(dir, filepath.Base(file))]; extra {
			continue
		}
		name, _ := packageName(file)
		out[strings.TrimSuffix(name, "_test")] = true
	}
	return out
}

// packageName returns the name in a file's package clause and its offset, or
// "" when it has none.
func packageName(file string) (string, int) {
	src, err := load.ReadFile(file)
	if err != nil {
		return "", 0
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, src, parser.PackageClauseOnly)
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
	rel, ok := r.RelDir(dir)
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
