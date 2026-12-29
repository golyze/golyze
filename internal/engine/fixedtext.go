package engine

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/fix"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/suppress"
)

// removals finds the fixes that remove unused rule IDs from comments.
type removals struct {
	read  func(string) ([]byte, error)
	files map[string]removable
}

// of returns the fix that removes an unused rule ID, or nil.
func (r removals) of(c *config.Config, u ruleUse) *report.Fix {
	pos := u.Pos
	in, ok := r.files[pos.Filename]
	if !ok {
		if src, err := r.read(pos.Filename); err == nil {
			in = withoutRules(pos.Filename, src)
		}
		r.files[pos.Filename] = in
	}
	own := linters.Get(report.OwnLinter).Checks
	i := slices.IndexFunc(own, func(c *linters.Check) bool { return c.ID() == linters.UnusedSuppression })
	fix := &report.Fix{Safe: isSafe(c, own[i], pos.Filename)}
	edit, ok := in.edits[pos.Offset]
	switch {
	case in.importsC:
		fix.LeftOut = importsC
	case !ok:
		return nil
	default:
		edit.Of = u.Of
		fix.Edits = []report.Edit{edit}
	}
	return fix
}

// removable is what of finds in a file: the edits by the offset of the ID.
type removable struct {
	edits    map[int]report.Edit
	importsC bool
}

// withoutRules returns, for each rule ID in the suppression comments of a
// file, the edit that removes it, by its offset.
func withoutRules(name string, src []byte) removable {
	comments, importsC := editableComments(name, src)
	out := map[int]report.Edit{}
	for _, c := range comments {
		for _, r := range c.Rules {
			if e, ok := without(name, src, c, map[int]bool{r.Pos.Offset: true}); ok {
				out[r.Pos.Offset] = e
			}
		}
	}
	return removable{out, importsC}
}

// JoinRemovals gives the findings about unused rule IDs in one comment the same
// fix, which removes all of them: their own ones overlap, and the whole comment
// goes when no ID is left. Comments on lines next to each other share one too,
// as fixes that touch are not applied together.
func JoinRemovals(read func(string) ([]byte, error), issues []report.Issue) error {
	unused := map[string]map[int]bool{} // by file, the offsets of the IDs
	for _, is := range issues {
		if unused[is.Pos.Filename] == nil {
			unused[is.Pos.Filename] = map[int]bool{}
		}
		unused[is.Pos.Filename][is.Pos.Offset] = true
	}
	joined := map[string]map[int]report.Edit{}
	for name, at := range unused {
		src, err := read(name)
		if err != nil {
			return err
		}
		joined[name] = map[int]report.Edit{}
		comments, _ := editableComments(name, src)
		slices.SortFunc(comments, func(a, b *suppress.Comment) int { return a.Pos.Offset - b.Pos.Offset })
		var last report.Edit
		var ids []int // that last removes
		for _, c := range comments {
			if !slices.ContainsFunc(c.Rules, func(r suppress.Rule) bool { return at[r.Pos.Offset] }) {
				continue
			}
			e, ok := without(name, src, c, at)
			if !ok {
				continue
			}
			if len(ids) > 0 && last.End == e.Start {
				e.Start, e.Text = last.Start, last.Text+e.Text
			} else {
				ids = nil
			}
			for _, r := range c.Rules {
				ids = append(ids, r.Pos.Offset)
			}
			for _, id := range ids {
				joined[name][id] = e
			}
			last = e
		}
	}
	for i, is := range issues {
		if e, ok := joined[is.Pos.Filename][is.Pos.Offset]; ok {
			e.Of = is.Fix().Edits[0].Of
			issues[i].SetFix(&report.Fix{Safe: is.Fix().Safe, Edits: []report.Edit{e}})
		}
	}
	return nil
}

// editableComments returns the suppression comments of a file, or none when an
// edit of them is not possible, as in one that imports "C".
func editableComments(name string, src []byte) (comments []*suppress.Comment, importsC bool) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ParseComments|parser.SkipObjectResolution)
	// The package has the output of cgo for a file that imports "C", so the
	// next run would not see what an edit does to it.
	if err != nil {
		return nil, false
	}
	if slices.ContainsFunc(f.Imports, func(i *ast.ImportSpec) bool { return i.Path.Value == `"C"` }) {
		return nil, true
	}
	return suppress.Parse(fset, f), false
}

// without returns the edit that removes the unused ones of the rule IDs of a
// comment, given by their offsets, or the whole comment when no other is left.
func without(name string, src []byte, c *suppress.Comment, unused map[int]bool) (report.Edit, bool) {
	if len(c.Rules) == 0 {
		return report.Edit{}, false
	}
	var left []string
	for _, r := range c.Rules {
		if !unused[r.Pos.Offset] {
			left = append(left, r.ID)
		}
	}
	start, end, text := c.Keep(src, left)
	return report.Edit{File: name, Start: start, End: end, Text: text}, end <= len(src)
}

// keepWritable drops the fixes that change a file golyze must not write.
func keepWritable(files func() *writable, issues []report.Issue) {
	for i := range issues {
		fix := issues[i].Fix()
		if fix == nil {
			continue
		}
		if slices.ContainsFunc(fix.Edits, func(e report.Edit) bool { return !files().has(e.File) }) {
			issues[i].LeaveOutFix("it edits a file that golyze does not write, such as one behind a symbolic link or of another module")
		}
	}
}

// keepCovering drops the fixes after which a suppression comment would cover
// other code. commented are the files with such a comment.
func keepCovering(read func(string) ([]byte, error), commented map[string]bool, issues []report.Issue) {
	texts := map[string]*fix.Text{}
	for i := range issues {
		f := issues[i].Fix()
		if f == nil {
			continue
		}
		for name, edits := range f.ByFile() {
			if !commented[name] {
				continue
			}
			text, ok := texts[name]
			if !ok {
				if src, err := read(name); err == nil {
					text = fix.ParseText(src)
				}
				texts[name] = text
			}
			if _, ok := text.Keep(edits); !ok {
				issues[i].LeaveOutFix("a //golyze:ignore could cover other code after it")
				break
			}
		}
	}
}

// keepImportedOnce drops the fixes after which a file imports a package
// twice, which staticcheck/ST1019 reports. An analyzer adds such an import when
// a declaration hides the name of the one that the file has.
func keepImportedOnce(read func(string) ([]byte, error), issues []report.Issue) {
	files := map[string]*fix.Imported{}
	for i := range issues {
		f := issues[i].Fix()
		if f == nil {
			continue
		}
		for name, edits := range f.ByFile() {
			if !fix.CanImport(edits) {
				continue
			}
			file, ok := files[name]
			if !ok {
				src, _ := read(name)
				file = fix.ParseImported(src)
				files[name] = file
			}
			if path := file.Second(edits); path != "" {
				issues[i].LeaveOutFix("it imports " + strconv.Quote(path) + " a second time")
				break
			}
		}
	}
}

// commentedFiles returns the files with a suppression comment, valid or not.
func commentedFiles(uses []ruleUse, issues []report.Issue) map[string]bool {
	out := map[string]bool{}
	for _, u := range uses {
		out[u.Pos.Filename] = true
	}
	for _, is := range issues {
		if is.Rule == linters.InvalidSuppression {
			out[is.Pos.Filename] = true
		}
	}
	return out
}

// writable knows the files golyze may write: regular ones in a package of a
// main module that no symbolic link leads to. A vendored package and a module
// that a replace directive names can be in the directory of a main module, so
// the path alone does not tell. With a link, the run has the file under two
// names, and only one of them would get the new text.
type writable struct {
	modules map[string]string // file of a main module → the module's directory
	dirs    map[string]string // directory → without symbolic links
	names   map[string]string // file without symbolic links → its first name
	shared  map[string]bool   // file without symbolic links that has more names
	known   map[string]bool
	edited  *edited
}

func newWritable(g *load.Graph, ed *edited) *writable {
	w := &writable{modules: map[string]string{}, dirs: map[string]string{}, names: map[string]string{}, shared: map[string]bool{}, known: map[string]bool{}, edited: ed}
	seen := map[string]bool{}
	if g.GoEnv["GOOS"] == "" {
		// The go command did not say where the module cache and go.work are.
		return w
	}
	modcache, own := g.GoEnv["GOMODCACHE"], map[string]bool{}
	var names []string
	for _, p := range g.Packages {
		if p.Module == nil || g.ModCache().Immutable(p) {
			continue
		}
		dir := p.Module.Dir
		if _, known := own[dir]; !known && p.Module.Main {
			own[dir] = !inside(dir, modcache) && !inside(w.dir(dir), modcache) && !w.linked(dir, g.GoEnv["GOWORK"])
		}
		for _, name := range p.Sources {
			name = ed.original(name)
			if p.Module.Main && own[dir] {
				w.modules[name] = dir
			}
			if !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}
	links := make([]bool, len(names))
	var wg sync.WaitGroup
	const chunk = 64
	for start := 0; start < len(names); start += chunk {
		wg.Go(func() {
			for i := start; i < min(start+chunk, len(names)); i++ {
				links[i] = isLink(names[i])
			}
		})
	}
	wg.Wait()
	for i, name := range names {
		at := w.place(name, links[i])
		if _, ok := w.names[at]; ok {
			w.shared[at] = true
		}
		w.names[at] = name
	}
	return w
}

func isLink(name string) bool {
	fi, err := os.Lstat(name)
	return err == nil && fi.Mode()&fs.ModeSymlink != 0
}

// linked reports whether a go.work names a module by a symbolic link. One in
// the path that the two share is how the user got here.
func (w *writable) linked(module, work string) bool {
	if work == "" || work == "off" {
		return false
	}
	shared := filepath.Dir(work)
	for {
		rel, err := filepath.Rel(shared, module)
		if err != nil {
			return true
		}
		if filepath.IsLocal(rel) {
			return w.dir(module) != filepath.Join(w.dir(shared), rel)
		}
		if filepath.Dir(shared) == shared {
			return true
		}
		shared = filepath.Dir(shared)
	}
}

// inside reports whether dir is root or below it, whatever the names say: they
// can differ by links, and by case.
func inside(dir, root string) bool {
	at, err := os.Stat(root)
	if err != nil {
		return false
	}
	for {
		if fi, err := os.Stat(dir); err == nil && os.SameFile(fi, at) {
			return true
		}
		above := filepath.Dir(dir)
		if above == dir {
			return false
		}
		dir = above
	}
}

// dir is filepath.EvalSymlinks, which looks at every directory above again for
// each one. A directory that is not there, as of a new file in an editor, is
// below what is above it. It is empty when that cannot be told.
func (w *writable) dir(dir string) string {
	at, ok := w.dirs[dir]
	if !ok {
		above := filepath.Dir(dir)
		fi, err := os.Lstat(dir)
		there := err == nil && fi.Mode()&fs.ModeSymlink == 0
		if above == dir || !there && !errors.Is(err, fs.ErrNotExist) {
			at, _ = filepath.EvalSymlinks(dir)
		} else if above = w.dir(above); above != "" {
			at = filepath.Join(above, filepath.Base(dir))
		}
		w.dirs[dir] = at
	}
	return at
}

func (w *writable) real(name string) string { return w.place(name, isLink(name)) }

func (w *writable) place(name string, link bool) string {
	if link {
		at, _ := filepath.EvalSymlinks(name)
		return at
	}
	return filepath.Join(w.dir(filepath.Dir(name)), filepath.Base(name))
}

func (w *writable) has(name string) bool {
	ok, known := w.known[name]
	if !known {
		ok = w.check(name)
		w.known[name] = ok
	}
	return ok
}

func (w *writable) check(name string) bool {
	module, ok := w.modules[name]
	if !ok || w.shared[w.real(name)] {
		return false
	}
	// An editor can have a new file that was never saved.
	fi, err := os.Lstat(name)
	if created := errors.Is(err, fs.ErrNotExist) && w.edited.files[name] != ""; !created && (err != nil || !fi.Mode().IsRegular()) {
		return false
	}
	rel, err := filepath.Rel(module, filepath.Dir(name))
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	// go takes such a directory below the top for one of the module, and, where
	// case does not count, also Vendor.
	if slices.ContainsFunc(strings.Split(filepath.ToSlash(rel), "/"), func(name string) bool { return strings.EqualFold(name, "vendor") }) {
		return false
	}
	at := w.dir(module)
	return at != "" && w.dir(filepath.Dir(name)) == filepath.Join(at, rel)
}

// countSafe counts the issues that golyze run --fix can fix.
func countSafe(issues []report.Issue) int {
	n := 0
	for _, is := range issues {
		if f := is.Fix(); f != nil && f.Safe && is.Level != config.Shadow.String() {
			n++
		}
	}
	return n
}

// packagesOf lists the packages of the main modules and the others that import
// one of them, and the type errors in those with an edited file.
func packagesOf(g *load.Graph, roots map[*load.Package]bool, state map[*load.Package]*pkgState) ([]Package, []TypeError) {
	known := map[*load.Package]bool{}
	var listed func(p *load.Package) bool
	listed = func(p *load.Package) bool {
		in, ok := known[p]
		if !ok {
			in = !p.IsTestMain() && (p.Module != nil && p.Module.Main || slices.ContainsFunc(deps(p), listed))
			known[p] = in
		}
		return in
	}
	var out []Package
	var errors []TypeError
	for _, p := range g.Packages {
		if !listed(p) {
			continue
		}
		pkg := Package{ID: p.ID, Path: strings.TrimSuffix(p.PkgPath, "_test"), Dir: p.Dir, Root: roots[p]}
		if st := state[p]; st != nil {
			pkg.Untyped = st.untyped
			errors = append(errors, st.errors...)
		}
		for _, d := range deps(p) {
			if listed(d) {
				pkg.Imports = append(pkg.Imports, d.ID)
			}
		}
		out = append(out, pkg)
	}
	return out, errors
}
