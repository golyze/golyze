package changed

import (
	"bytes"
	"cmp"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/report"
)

// Edits tells which declarations a change wrote, edited, removed, renamed or moved.
// They are compared by their text, without the space around lines: one that is only
// somewhere else was not edited.
type Edits struct {
	repo *Repo
	ref  Reference
	diff *Diff
	now  map[string][]*unit // by the file in the working tree
	// touched are the declarations of which the change left something else than it
	// found, by their entry with the directory in the repository.
	touched map[baseline.Entry]bool
	// was has, for a declaration that was renamed or moved to another package, the one
	// that it had been. The key is where it would be at the reference if only its file
	// had moved.
	was map[place]place
	// movedFrom has the entry of before for one that is another now, also as its file is
	// another one. Both are as those of touched.
	movedFrom map[baseline.Entry]baseline.Entry
	// had has the declarations of each file that the change edited or removed, as
	// it was at the reference.
	had   map[string]map[place]bool
	names names
	paths importPaths
	// records are those of recordBefore, by module.
	records map[string]baseline.Counts
	// Renames are the rules that the change renamed, by module. The record from before
	// it has their old IDs.
	Renames map[string]baseline.Renames
	// Checked reports whether the findings of a file at the reference, by its path in the
	// working tree, are known. Without it none are, and one in code of which the change
	// left all but a name can be an old one: see Wrote.
	Checked func(file string) bool
	// comparable returns a file of the reference, or of its history, as it is to be compared.
	comparable func(name string, data []byte) []byte
}

// place is a declaration in a package directory of the repository, named as in
// baseline.Decls.
type place struct {
	dir  string
	test bool
	decl string
}

// entry is the entry of a declaration in a file, with the directory in the repository.
func (p place) entry(file string) baseline.Entry {
	return baseline.Entry{Dir: p.dir, Test: p.test, Decl: p.decl}.In(file)
}

// unit is a declaration or import in a file.
type unit struct {
	// file is its file, and oldFile the one that git takes for it at the reference.
	file, oldFile string
	// at is where it is, and old where it was unless it moved: git can have
	// followed its file to another directory.
	at, old  place
	span     baseline.Span
	imported bool
	pkg      string
	lines    []string
	numbers  []int // of the lines in the file
	edited   bool
	paired   bool  // stands for one on the other side
	was      *unit // that one, when this is of the working tree
}

// Edits compares the declarations of the Go files that the change touched. text
// returns a file of the reference as it is to be compared; see Match.
func (r *Repo) Edits(ref Reference, diff *Diff, text func(name string, data []byte) []byte) (*Edits, error) {
	e := &Edits{repo: r, ref: ref, diff: diff, comparable: text, now: map[string][]*unit{}, touched: map[baseline.Entry]bool{}, was: map[place]place{}, movedFrom: map[baseline.Entry]baseline.Entry{}, had: map[string]map[place]bool{}}
	isGo := func(name string) bool { return strings.HasSuffix(name, ".go") }
	removed := slices.DeleteFunc(diff.Removed(), func(n string) bool { return !isGo(n) })
	contents, err := r.contents(ref, removed)
	if err != nil {
		return nil, err
	}
	var olds, news []*unit
	imports := map[string]map[string]bool{} // the lines, by the file at the reference
	packages := map[string]string{}         // the names, by the file at the reference
	before := func(name string, data []byte) {
		imports[name], e.had[name] = map[string]bool{}, map[place]bool{}
		for _, u := range unitsOf(name, name, text(name, data)) {
			packages[name] = u.pkg
			if u.imported {
				imports[name][strings.Join(u.lines, "\n")] = true
			} else {
				olds = append(olds, u)
				e.had[name][u.at] = true
			}
		}
	}
	after := func(name string, data []byte) {
		old := diff.Old(name)
		e.now[name] = unitsOf(name, cmp.Or(old, name), lines(data))
		for _, u := range e.now[name] {
			if u.imported {
				u.edited = !imports[old][strings.Join(u.lines, "\n")]
			} else {
				news = append(news, u)
			}
		}
	}
	for i, name := range removed {
		before(name, contents[i])
	}
	for _, name := range diff.Changed() {
		if !isGo(name) {
			continue
		}
		data, err := os.ReadFile(r.path(name))
		if err != nil {
			continue // such as a link to nothing, which has no finding
		}
		after(name, data)
	}
	linked, err := r.linkedFiles(ref, diff)
	if err != nil {
		return nil, err
	}
	for _, l := range linked {
		before(l.name, l.before)
		after(l.name, l.now)
	}
	if e.paths, err = r.renamedPaths(ref, diff); err != nil {
		return nil, err
	}
	// A package with another name is known by the new one, as in util.Old.
	for name, units := range e.now {
		was := packages[diff.Old(name)]
		if len(units) == 0 || was == "" || was == "main" || units[0].pkg == "main" {
			continue
		}
		e.names.add(strings.TrimSuffix(was, "_test"), strings.TrimSuffix(units[0].pkg, "_test"))
	}
	e.pair(olds, news)
	if err := diff.apart.failed(); err != nil {
		return nil, err
	}
	for name, f := range diff.files {
		if f.old == "" || f.old == name {
			continue
		}
		for _, test := range []bool{false, true} {
			at := func(name string) baseline.Entry { return outside(name, test) }
			e.movedFrom[at(name)] = at(f.old)
		}
	}
	// Assembly has no declarations: its entries in the baseline are by file.
	gone := slices.DeleteFunc(diff.Removed(), func(n string) bool { return !isGo(n) && !report.IsAssembly(n) })
	for _, name := range slices.Concat(gone, diff.Changed()) {
		if f := diff.files[name]; f == nil || f.old != name || len(f.hunks) > 0 {
			for _, test := range []bool{false, true} {
				e.touched[outside(name, test)] = true
			}
		}
	}
	return e, nil
}

// outside is the entry of what is outside all declarations of a file.
func outside(file string, test bool) baseline.Entry {
	return place{path.Dir(file), test, baseline.OfFile(file)}.entry(file)
}

// kept returns a function that reports whether a file that the run did not check
// still has the code of a finding of the reference: its declaration, or outside of
// all declarations, its line in the same file. A declaration that another file had
// too, as one for another platform has, does not count there.
func (e *Edits) kept(unchecked func(name string) bool) func(file string, at place, line []byte) bool {
	decls := map[place][]string{} // the old names of the files, by what they declare
	lines := map[string]map[string]bool{}
	for _, name := range e.diff.Changed() {
		if !unchecked(name) {
			continue
		}
		old := e.diff.Old(name)
		for _, u := range e.now[name] {
			was, renamed := e.was[u.old]
			if !renamed {
				was = u.old
			}
			decls[was] = append(decls[was], old)
		}
		if data, err := os.ReadFile(e.repo.path(name)); err == nil && old != "" {
			lines[old] = map[string]bool{}
			for line := range strings.SplitSeq(string(e.text(data)), "\n") {
				lines[old][strings.TrimSpace(line)] = true
			}
		}
	}
	whole := map[string]bool{} // whether a file is as it was, and not checked now
	return func(file string, at place, line []byte) bool {
		is, known := whole[file]
		if !known {
			// As of a directory that became a module of its own.
			is = e.diff.same(file) && unchecked(file)
			whole[file] = is
		}
		if is {
			return true
		}
		if strings.HasPrefix(at.decl, baseline.FileMark) {
			return lines[file][string(bytes.TrimSpace(line))]
		}
		return slices.ContainsFunc(decls[at], func(old string) bool { return old == file || !e.had[old][at] })
	}
}

// unitsOf reads the declarations and imports of a file, which was at old before.
func unitsOf(name, old string, data []byte) []*unit {
	fset := token.NewFileSet()
	f, _ := parser.ParseFile(fset, name, data, parser.ParseComments|parser.SkipObjectResolution)
	if f == nil {
		return nil
	}
	text := strings.Split(string(data), "\n")
	decls, before := baseline.DeclsOf(fset, f, name), baseline.DeclsOf(fset, f, old)
	var out []*unit
	add := func(s baseline.Span, was string, imported bool) {
		u := &unit{file: name, oldFile: old, at: place{path.Dir(name), decls.Test, s.Name}, old: place{path.Dir(old), decls.Test, was}, span: s, imported: imported, pkg: f.Name.Name}
		from := min(max(s.From.Line-1, 0), len(text))
		for i, line := range text[from:max(from, min(s.To.Line, len(text)))] { // a syntax error can leave no end
			if line = strings.TrimSpace(line); line != "" {
				u.lines, u.numbers = append(u.lines, line), append(u.numbers, from+i+1)
			}
		}
		out = append(out, u)
	}
	for _, i := range f.Imports {
		from := i.Pos()
		if i.Doc != nil {
			from = i.Doc.Pos()
		}
		add(baseline.Span{From: fset.PositionFor(from, false), To: fset.PositionFor(i.End(), false)}, "", true)
	}
	for i, s := range decls.Spans() {
		add(s, before.Spans()[i].Name, false)
	}
	return out
}

// pair finds what each declaration was, and marks the edited ones.
func (e *Edits) pair(olds, news []*unit) {
	take := func(u, was *unit, same bool) {
		u.paired, was.paired, u.edited, u.was = true, true, !same, was
		now, before := u.at.entry(u.file), was.at.entry(was.file)
		if now != before {
			e.movedFrom[now] = before
		}
		if !same || now != before {
			e.touched[before], e.touched[now] = true, true
		}
	}
	type key struct {
		place
		group bool
	}
	left := map[key][]*unit{}
	for _, u := range olds {
		k := key{u.at, u.span.Group}
		left[k] = append(left[k], u)
	}
	// By name, first those with the same text: a file can have several of `init`.
	same := func(u *unit, was *unit) bool { return slices.Equal(e.names.all(u.lines), e.names.all(was.lines)) }
	named := func(want func(u, was *unit) bool) {
		for _, u := range news {
			for _, was := range left[key{u.old, u.span.Group}] {
				if !u.paired && !was.paired && want(u, was) {
					take(u, was, same(u, was))
				}
			}
		}
	}
	// Of files for different builds that declare the same name, a new one can be a copy
	// of another that stays as it is.
	named(func(u, was *unit) bool { return u.oldFile == was.file && same(u, was) })
	named(same)
	there := map[place]bool{} // the names that the working tree still has
	for _, u := range news {
		there[u.old] = true
	}
	var gone, added []*unit
	for _, u := range olds {
		if !u.paired && !there[u.at] {
			gone = append(gone, u)
		}
	}
	for _, u := range news {
		if !u.paired && len(left[key{u.old, u.span.Group}]) == 0 {
			added = append(added, u)
		}
	}
	renamed := otherReceiver(gone, added)
	is := map[*unit]bool{}
	for _, p := range renamed {
		is[p.was], is[p.now] = true, true
	}
	isPaired := func(u *unit) bool { return is[u] }
	renamed = append(renamed, alike(slices.DeleteFunc(gone, isPaired), slices.DeleteFunc(added, isPaired), e.diff.apart.became)...)
	for _, p := range renamed {
		e.names.join(p.was, p.now)
		e.was[p.now.old] = p.was.at
	}
	for _, p := range renamed {
		take(p.now, p.was, same(p.now, p.was))
	}
	named(func(u, was *unit) bool { return true })
	for _, u := range slices.Concat(olds, news) {
		if !u.paired {
			u.edited = true
			e.touched[u.at.entry(u.file)] = true
		}
	}
}

type renaming struct{ was, now *unit }

// withoutStar is the name of a declaration with a value receiver for a pointer. A type
// cannot have both methods.
func withoutStar(decl string) string {
	if rest, ok := strings.CutPrefix(decl, "(*"); ok {
		return "(" + rest
	}
	return decl
}

// otherReceiver pairs the methods whose receiver changed between a value and a
// pointer: the name of the declaration has it.
func otherReceiver(gone, added []*unit) []renaming {
	key := func(p place) place {
		p.decl = withoutStar(p.decl)
		return p
	}
	was := map[place]*unit{}
	for _, u := range gone {
		was[key(u.at)] = u
	}
	var out []renaming
	for _, u := range added {
		if old := was[key(u.old)]; old != nil && old.at.decl != u.old.decl {
			out = append(out, renaming{old, u})
			delete(was, key(u.old))
		}
	}
	return out
}

// alike pairs the declarations that are gone with new ones that have the same text
// apart from the name, or most of its lines, when one can have become the other.
func alike(gone, added []*unit, became func(was, now *unit) bool) []renaming {
	// Lines without a word, such as a brace, are in all of them.
	linesOf := func(u *unit) []string {
		var out []string
		for _, line := range u.lines {
			if word().MatchString(line) {
				out = append(out, line)
			}
		}
		return out
	}
	// Lines that so many have tell nothing, and would take long.
	const common = 50
	// index returns a function that adds those of forms which share a line.
	index := func(forms [][]string) func(lines []string, found map[int]bool) {
		having, whole := map[string][]int{}, make([]string, len(forms))
		for i, lines := range forms {
			whole[i] = strings.Join(lines, "\n")
			for _, line := range slices.Compact(slices.Sorted(slices.Values(lines))) {
				having[line] = append(having[line], i)
			}
		}
		return func(lines []string, found map[int]bool) {
			all, seen := strings.Join(lines, "\n"), map[string]bool{}
			for _, line := range lines {
				if seen[line] {
					continue
				}
				seen[line] = true
				in := having[line]
				if len(in) > common {
					in = slices.DeleteFunc(slices.Clone(in), func(i int) bool { return whole[i] != all })
				}
				for _, i := range in {
					found[i] = true
				}
			}
		}
	}
	// A pair shares lines with each one's own name hidden, or only once every
	// name is: a line with a call of the other's name is equal in no other form.
	anyName := map[string]bool{}
	for _, u := range slices.Concat(gone, added) {
		for _, w := range ownName(u.at.decl) {
			anyName[w] = true
		}
	}
	coarse := func(lines []string) []string {
		out := make([]string, len(lines))
		for i, line := range lines {
			out[i] = word().ReplaceAllStringFunc(line, func(w string) string {
				if anyName[w] {
					return "_"
				}
				return w
			})
		}
		return out
	}
	texts, hidden, owns := make([][]string, len(added)), make([][]string, len(added)), make([][]string, len(added))
	for i, u := range added {
		lines := linesOf(u)
		owns[i] = ownName(u.at.decl)
		texts[i], hidden[i] = mask(lines, owns[i]), coarse(lines)
	}
	byOwnName, byAnyName := index(texts), index(hidden)
	type match struct {
		renaming
		same  int // of 1000 lines
		close int // how much of the name and place is the same
	}
	var found []match
	for _, was := range gone {
		lines, own := linesOf(was), ownName(was.at.decl)
		masked, candidates := mask(lines, own), map[int]bool{}
		byOwnName(masked, candidates)
		byAnyName(coarse(lines), candidates)
		for i := range candidates {
			now := added[i]
			// The two names count as one on both sides: a body can call others
			// of the same name, which the rename leaves as they are.
			a, b := masked, texts[i]
			if !slices.Equal(own, owns[i]) { // such as of a declaration that only moved
				a, b = mask(a, owns[i]), mask(b, own)
			}
			n := shared(a, b)
			if most := max(len(masked), len(texts[i])); n*2 > most && was.span.Group == now.span.Group && became(was, now) {
				m := match{renaming{was, now}, n * 1000 / most, 0}
				if was.at.dir == now.old.dir {
					m.close = 1
				}
				if was.at.decl == now.old.decl {
					m.close += 2
				}
				found = append(found, m)
			}
		}
	}
	slices.SortStableFunc(found, func(a, b match) int {
		return cmp.Or(b.same-a.same, b.close-a.close, cmp.Compare(a.was.at.decl, b.was.at.decl), cmp.Compare(a.now.at.decl, b.now.at.decl), cmp.Compare(a.was.at.dir, b.was.at.dir), cmp.Compare(a.now.at.dir, b.now.at.dir))
	})
	var out []renaming
	taken := map[*unit]bool{}
	for _, m := range found {
		if !taken[m.was] && !taken[m.now] {
			taken[m.was], taken[m.now] = true, true
			out = append(out, m.renaming)
		}
	}
	return out
}

// mask returns the lines with _ for the words of a declaration's name.
func mask(lines, own []string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = line
		if !slices.ContainsFunc(own, func(w string) bool { return strings.Contains(line, w) }) {
			continue
		}
		out[i] = qualified().ReplaceAllStringFunc(line, func(w string) string {
			first, second, dot := strings.Cut(w, ".")
			if slices.Contains(own, first) {
				first = "_"
			}
			// After a dot, the name of a function is that of another package.
			if !dot {
				return first
			}
			if len(own) > 1 && slices.Contains(own, second) {
				second = "_"
			}
			return first + "." + second
		})
	}
	return out
}

// shared counts the lines that both have, each as often as the one with fewer.
func shared(a, b []string) int {
	left := map[string]int{}
	for _, line := range b {
		left[line]++
	}
	n := 0
	for _, line := range a {
		if left[line] > 0 {
			left[line]--
			n++
		}
	}
	return n
}

const wordPattern = `[\pL_][\pL\pN_]*`

// Only a comparison compiles these: the tables of the letters took 0.3ms of
// every run, of which one with no change takes 20.
var (
	word = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(wordPattern) })
	// qualified is a word with the one after its dot.
	qualified = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(wordPattern + `(?:\.` + wordPattern + `)?`)
	})
)

// ownName returns the words that a declaration is named by: a method has its
// receiver and its name.
func ownName(decl string) []string {
	if decl, _, found := strings.Cut(decl, baseline.FileMark); found {
		return []string{decl} // init and _
	}
	return word().FindAllString(decl, -1)
}

// renamedAt reports whether a declaration that the change did not edit has another name
// now, not counting the receiver of a method, or other names on a line.
func (u *unit) renamedAt(line int) bool {
	last := func(u *unit) []string {
		words := ownName(u.at.decl)
		return words[max(len(words)-1, 0):]
	}
	if !slices.Equal(last(u), last(u.was)) {
		return true
	}
	i := slices.Index(u.numbers, line)
	return i >= 0 && u.lines[i] != u.was.lines[i]
}

// names has, for each name that was renamed, the one that stands for all that it had.
type names map[string]string

// standing returns a function that reports whether a line that in returned has one of
// the names that stand for others.
func (n names) standing() func(line string) bool {
	roots := map[string]bool{}
	for name := range n {
		roots[n.of(name)] = true
	}
	return func(line string) bool {
		return slices.ContainsFunc(qualified().FindAllString(line, -1), func(w string) bool {
			a, b, _ := strings.Cut(w, ".")
			return roots[w] || roots[a] || roots[b]
		})
	}
}

func (n *names) join(was, now *unit) {
	a, b := ownName(was.at.decl), ownName(now.at.decl)
	if len(a) != len(b) {
		return // a method that became a function
	}
	for i := range a {
		if a[i] != b[i] {
			n.add(a[i], b[i])
		}
	}
	if len(a) == 1 && was.at.dir != now.old.dir {
		n.add(was.pkg+"."+a[0], now.pkg+"."+b[0])
	}
}

func (n *names) add(a, b string) {
	if a, b = n.of(a), n.of(b); a != b {
		if *n == nil {
			*n = names{}
		}
		(*n)[a] = b
	}
}

func (n names) of(name string) string {
	for n[name] != "" {
		name = n[name]
	}
	return name
}

// in returns a text with one name for all that a declaration had.
func (n names) in(text string) string {
	if len(n) == 0 {
		return text
	}
	return qualified().ReplaceAllStringFunc(text, func(w string) string {
		if to := n.of(w); to != w {
			return to
		}
		a, b, found := strings.Cut(w, ".")
		if !found {
			return w
		}
		w = n.of(a) + "." + n.of(b)
		return n.of(w)
	})
}

func (n names) all(lines []string) []string {
	if len(n) == 0 {
		return lines
	}
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = n.in(line)
	}
	return out
}

// Wrote reports whether a finding of the working tree is in a declaration or import
// that the change wrote or edited or, outside of both, in such a file. Of a finding that
// the code before the change did not have, a new name is an edit too: of the whole
// declaration that has it, and elsewhere of the line.
func (e *Edits) Wrote(is report.Issue) bool {
	at := is.Written()
	name, ok := e.repo.Rel(at.Filename)
	if !ok {
		return false
	}
	f := e.diff.files[name]
	if f == nil && len(e.now[name]) == 0 {
		return false
	}
	if u, ok := e.unitAt(name, at); ok {
		return u.edited || u.was != nil && e.Checked != nil && u.renamedAt(at.Line) && e.Checked(e.repo.path(u.was.file))
	}
	return f == nil || f.old == "" || len(f.hunks) > 0
}

// unitAt returns the declaration or import that a place belongs to, in a file that the
// change touched.
func (e *Edits) unitAt(name string, at token.Position) (*unit, bool) {
	return baseline.Find(e.now[name], func(u *unit) baseline.Span { return u.span }, at.Line, at.Column)
}

// Touched reports whether the change edited, removed or moved the declaration of an
// entry of the baseline of a module.
func (e *Edits) Touched(module string, entry baseline.Entry) bool {
	entry.Rule = ""
	dir, ok := e.repo.Rel(filepath.Join(module, filepath.FromSlash(entry.Dir)))
	if !ok {
		// Rel resolves the links above a name, which can be gone.
		top, in := e.repo.Rel(module)
		if !in {
			return false
		}
		dir = path.Join(top, entry.Dir)
	}
	at := entry
	if at.Dir = dir; e.touched[at] {
		return true
	}
	// A module that moved as a whole has the entries from where it was.
	from, err := e.repo.ModuleBefore(e.ref, e.diff, module)
	if err != nil || from == "" {
		return false
	}
	top, _ := e.repo.Rel(from)
	at.Dir = path.Join(top, entry.Dir)
	return e.touched[at]
}

// Left returns the number that an entry of the baseline of a module should have,
// which has recorded violations of which the code has left. In a declaration that
// the change did not touch it lowers only what the change itself recorded, such as
// for a function that one commit renamed and the next one removed. What a nested
// module has now is not in this one. An entry that names no file is that of no code.
func (e *Edits) Left(module string, entry baseline.Entry, recorded, left int) int {
	switch {
	case left >= recorded:
		return recorded
	case entry.Older(), e.Touched(module, entry), !baseline.InModule(module, entry.Dir):
		return left
	}
	before := e.RecordBefore(module)
	if before == nil {
		return recorded
	}
	return max(left, min(recorded, before[entry]))
}

// RecordBefore returns the numbers of the baseline that a module had at the
// reference, with the IDs that its rules have now, or nil when it cannot be read.
func (e *Edits) RecordBefore(module string) baseline.Counts {
	before, ok := e.records[module]
	if !ok {
		before = e.recordBefore(module)
		if e.records == nil {
			e.records = map[string]baseline.Counts{}
		}
		e.records[module] = before
	}
	return before
}

func (e *Edits) recordBefore(module string) baseline.Counts {
	real := pathname.Real(module) // see ModuleBefore
	from, err := e.repo.ModuleBefore(e.ref, e.diff, real)
	if err != nil {
		return nil
	}
	return e.recordAt(e.ref, cmp.Or(from, real), e.Renames[module])
}

// RecordIn returns the numbers of the baseline that a module has in a commit of the
// change, with the IDs that its rules have now, or nil when it cannot be read.
func (e *Edits) RecordIn(commit, module string) baseline.Counts {
	return e.recordAt(Reference{Commit: commit, Name: commit}, pathname.Real(module), e.Renames[module])
}

func (e *Edits) recordAt(ref Reference, module string, renames map[string]string) baseline.Counts {
	older, err := e.repo.FilesAt(ref, filepath.Join(module, ".golyze", "approvals"))
	if err != nil || len(older) > 0 {
		return nil
	}
	files, err := e.repo.FilesAt(ref, baseline.Path(module))
	if err != nil {
		return nil
	}
	record, err := baseline.At(module, files)
	if err != nil {
		return nil
	}
	record.Rename(renames)
	if record.Violations == nil {
		return baseline.Counts{}
	}
	return record.Violations
}

// EditsSinceLast returns what changed since the last commit after ref, up to head, that
// changed a file, or nil without one.
func (r *Repo) EditsSinceLast(ref Reference, head, file string) *Edits {
	name, ok := r.Rel(file)
	if !ok {
		return nil
	}
	last := r.ask("log", "-1", "--format=%H", ref.Commit+".."+head, "--", ":(top,literal)"+name)
	if last == "" {
		return nil
	}
	at := Reference{Commit: last, Name: last}
	diff, err := r.Diff(at)
	if err != nil {
		return nil
	}
	edits, err := r.Edits(at, diff, func(_ string, data []byte) []byte { return data })
	if err != nil {
		return nil
	}
	return edits
}

// MovedFrom returns the entry that one of a module was before its declaration was
// renamed or moved within the module.
func (e *Edits) MovedFrom(module string, entry baseline.Entry) (baseline.Entry, bool) {
	top, ok := e.repo.Rel(module)
	if !ok {
		return entry, false
	}
	at := entry
	at.Dir, at.Rule = path.Join(top, entry.Dir), ""
	was, ok := e.movedFrom[at]
	if !ok {
		return entry, false
	}
	dir, err := filepath.Rel(filepath.FromSlash(top), filepath.FromSlash(was.Dir))
	was.Dir, was.Rule = filepath.ToSlash(dir), entry.Rule
	return was, err == nil && filepath.IsLocal(dir)
}

// before returns the declaration at the reference that the one of a finding in a file
// of the working tree was, and whether it was renamed or moved. A receiver that is now a
// pointer, or no longer one, makes it no other declaration.
func (e *Edits) before(name string, p report.Place) (place, bool) {
	old := cmp.Or(e.diff.Old(name), name)
	at := place{path.Dir(old), p.ExternalTest, p.Decl}
	if decl, ok := strings.CutSuffix(p.Decl, baseline.OfFile(name)); ok {
		at.decl = decl + baseline.OfFile(old)
	}
	if was, ok := e.was[at]; ok {
		return was, was.dir != at.dir || was.test != at.test || withoutStar(was.decl) != withoutStar(at.decl)
	}
	return at, false
}

// text returns a file or a message with the one name for all that a declaration had.
func (e *Edits) text(data []byte) []byte {
	if len(e.names) == 0 {
		return data
	}
	return []byte(e.names.in(string(data)))
}

// oldText is text for a file of the reference.
func (e *Edits) oldText(data []byte) []byte { return e.text(e.paths.lines(data)) }
