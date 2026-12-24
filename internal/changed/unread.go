package changed

import (
	"cmp"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
)

// cgoExts are those of the files that only a package with cgo compiles.
var cgoExts = []string{".c", ".cc", ".cpp", ".cxx", ".h", ".hh", ".hpp", ".hxx", ".m"}

// unread returns files of the working tree that the code at ref can need
// although the run on the working tree, which depended on read, did not, as
// after a package got a go.mod of its own. They are those next to the files of
// a package that git has at ref and of which that run loaded none, and what
// the package embeds. The caller takes those of them that git ignores.
//
// It looks no further, because a file too many can hide a finding, or be a
// secret, while one too few only leaves a package uncompared.
func (t *Tree) unread(ref Reference, run Run, read []string) ([]string, error) {
	loaded := map[string]bool{}
	for _, f := range read {
		if name, ok := t.repo.Rel(f); ok && path.Ext(name) == ".go" {
			loaded[path.Dir(name)] = true
		}
	}
	out, err := t.repo.git(call{}, "ls-tree", "-r", "-z", "--name-only", ref.Commit)
	if err != nil {
		return nil, err
	}
	names := strings.Split(string(out), "\x00")
	used := t.used(run, names, loaded)
	// The files that git has of each package to look at, by its directory.
	left := map[string][]string{}
	for _, name := range names {
		if dir := path.Dir(name); path.Ext(name) == ".go" && !loaded[dir] && !inVendor(name) && used(dir) {
			left[dir] = append(left[dir], path.Base(name))
		}
	}
	if len(left) == 0 {
		return nil, nil
	}
	diff, err := run.Diff()
	if err != nil {
		return nil, err
	}
	moves, err := t.repo.movesTo(ref, diff)
	if err != nil {
		return nil, err
	}
	var files, goMods []string
	// The directories to look in, by the go.mod files that they are below.
	below := map[string][]string{}
	for _, was := range slices.Sorted(maps.Keys(left)) {
		for _, dir := range []string{was, moves.to[was]} {
			if dir == "" || !t.repo.plain(dir, true) {
				continue
			}
			below[dir] = nil
			for up := dir; up != "."; up = path.Dir(up) {
				if mod := path.Join(up, "go.mod"); isFile(filepath.Join(t.repo.Root, mod)) {
					below[dir] = append(below[dir], mod)
					goMods = append(goMods, mod)
				}
			}
		}
	}
	// A module that git ignores is not the repository's.
	slices.Sort(goMods)
	private, err := t.repo.ignored(slices.Compact(goMods))
	if err != nil {
		return nil, err
	}
	for _, was := range slices.Sorted(maps.Keys(left)) {
		for _, dir := range []string{was, moves.to[was]} {
			mods, ok := below[dir]
			if !ok || slices.ContainsFunc(mods, func(mod string) bool { return slices.Contains(private, mod) }) {
				continue
			}
			pkg := t.packageOfGit(was, left[was])
			files = append(files, t.besideGit(was, left[was], t.repo.compiled(dir, len(pkg.CgoFiles) > 0))...)
			for _, pattern := range slices.Concat(pkg.EmbedPatterns, pkg.TestEmbedPatterns, pkg.XTestEmbedPatterns) {
				files = append(files, t.repo.embedded(dir, pattern, run.CacheDir)...)
			}
		}
	}
	return files, nil
}

// packageOfGit reads the package of a directory of the tree from the files
// that git has there: the tree can have copies of an earlier run beside them.
func (t *Tree) packageOfGit(dir string, names []string) *build.Package {
	ctx := build.Default
	ctx.UseAllFiles, ctx.CgoEnabled = true, true
	ctx.ReadDir = func(in string) ([]fs.FileInfo, error) {
		var out []fs.FileInfo
		for _, name := range names {
			if fi, err := os.Lstat(filepath.Join(in, name)); err == nil {
				out = append(out, fi)
			}
		}
		return out, nil
	}
	// With an error it still has what it read.
	p, _ := ctx.ImportDir(filepath.Join(t.Path(t.repo.Root), dir), 0)
	return p
}

// besideGit leaves out the Go files that declare what a file that git has for
// the package declares, as one does that took the place of that file: with
// both, the old code would not type-check.
func (t *Tree) besideGit(dir string, tracked, candidates []string) []string {
	ctx := build.Default
	for _, f := range t.flags {
		if name, value := goFlag(f); name == "tags" {
			ctx.BuildTags = strings.Split(value, ",")
		}
	}
	// Files for other systems can declare the same, and only one is compiled.
	declared := func(file string) []string {
		if ok, err := ctx.MatchFile(filepath.Split(file)); err != nil || !ok {
			return nil
		}
		return declarations(file)
	}
	had := map[string]bool{}
	for _, name := range tracked {
		for _, d := range declared(filepath.Join(t.Path(t.repo.Root), dir, name)) {
			had[d] = true
		}
	}
	return slices.DeleteFunc(candidates, func(file string) bool {
		return path.Ext(file) == ".go" && slices.ContainsFunc(declared(file), func(d string) bool { return had[d] })
	})
}

// declarations returns the names that a Go file declares at the top, of which
// a package can have only one each. Those of an external test package are
// marked, since they are apart from the others.
func declarations(file string) []string {
	// With an error it still has what it read.
	f, _ := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
	if f == nil || f.Name == nil {
		return nil
	}
	var out []string
	add := func(name string) {
		if name == "_" || name == "init" {
			return
		}
		if strings.HasSuffix(f.Name.Name, "_test") {
			name = "_test " + name
		}
		out = append(out, name)
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil || len(d.Recv.List) == 0 {
				add(d.Name.Name)
				continue
			}
			recv := d.Recv.List[0].Type
			if star, ok := recv.(*ast.StarExpr); ok {
				recv = star.X
			}
			switch generic := recv.(type) {
			case *ast.IndexExpr:
				recv = generic.X
			case *ast.IndexListExpr:
				recv = generic.X
			}
			if id, ok := recv.(*ast.Ident); ok {
				add(id.Name + "." + d.Name.Name)
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					add(spec.Name.Name)
				case *ast.ValueSpec:
					for _, n := range spec.Names {
						add(n.Name)
					}
				}
			}
		}
	}
	return out
}

// plain reports whether a name leads to a directory or regular file of the
// working tree without a symbolic link, which can lead out of the repository.
func (r *Repo) plain(name string, dir bool) bool {
	for p, last := name, true; p != "."; p, last = path.Dir(p), false {
		fi, err := os.Lstat(filepath.Join(r.Root, p))
		if err != nil || last && !dir && !fi.Mode().IsRegular() || (!last || dir) && !fi.IsDir() {
			return false
		}
	}
	return true
}

// compiled returns the files in a directory that go compiles.
func (r *Repo) compiled(dir string, cgo bool) []string {
	entries, _ := os.ReadDir(filepath.Join(r.Root, dir))
	var out []string
	for _, e := range entries {
		ext := path.Ext(e.Name())
		if e.Type().IsRegular() && !strings.HasPrefix(e.Name(), ".") && !strings.HasPrefix(e.Name(), "_") &&
			(ext == ".go" || ext == ".s" || ext == ".syso" || cgo && slices.Contains(cgoExts, ext)) {
			out = append(out, filepath.Join(r.Root, dir, e.Name()))
		}
	}
	return out
}

// embedded returns the files that a go:embed pattern of the package in dir
// takes, as the go command does, but none through a symbolic link.
func (r *Repo) embedded(dir, pattern, cacheDir string) []string {
	pattern, all := strings.CutPrefix(pattern, "all:")
	in := filepath.Join(r.Root, dir)
	// Glob would take a * of the directory's own name for a wildcard.
	matches, err := fs.Glob(os.DirFS(in), pattern)
	if err != nil {
		return nil
	}
	var out []string
	for _, match := range matches {
		name := path.Join(dir, match)
		fi, err := os.Lstat(filepath.Join(r.Root, name))
		if err != nil || !r.plain(name, fi.IsDir()) || inModuleBelow(r.Root, dir, name, fi.IsDir()) {
			continue
		}
		top := filepath.Join(r.Root, name)
		_ = filepath.WalkDir(top, func(file string, e fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			hidden := strings.HasPrefix(e.Name(), ".") || strings.HasPrefix(e.Name(), "_")
			switch {
			case file != top && hidden && !all, e.IsDir() && file != top && isFile(filepath.Join(file, "go.mod")), e.IsDir() && file == cacheDir:
				if e.IsDir() {
					return filepath.SkipDir
				}
			case e.Type().IsRegular():
				out = append(out, file)
			}
			return nil
		})
	}
	return out
}

// inModuleBelow reports whether a name is in a module of its own below the
// package's directory, whose files the package cannot embed.
func inModuleBelow(root, pkg, name string, dir bool) bool {
	if !dir {
		name = path.Dir(name)
	}
	for ; name != pkg && name != "."; name = path.Dir(name) {
		if isFile(filepath.Join(root, name, "go.mod")) {
			return true
		}
	}
	return false
}

// used returns a function that reports whether a directory of the reference was
// in a module that the code there can use: one that the run on the working tree
// started in or loaded from, or one that such a module or the workspace takes
// from a directory. Other modules of the repository can be many and large.
func (t *Tree) used(run Run, names []string, loaded map[string]bool) func(string) bool {
	mods := map[string]bool{}
	for _, name := range names {
		if path.Base(name) == "go.mod" {
			mods[path.Dir(name)] = true
		}
	}
	moduleOf := func(dir string) string {
		for !mods[dir] && dir != "." {
			dir = path.Dir(dir)
		}
		return dir
	}
	used := map[string]bool{}
	var use func(dir string)
	// take uses the module in a directory that a file of the tree names.
	take := func(file, name string) {
		if rel, ok := relTo(t.Path(t.repo.Root), local(file, name)); ok && mods[rel] {
			use(rel)
		}
	}
	use = func(dir string) {
		if used[dir] {
			return
		}
		used[dir] = true
		file := filepath.Join(t.Path(t.repo.Root), dir, "go.mod")
		data, err := os.ReadFile(file)
		if err != nil {
			return
		}
		if f, err := modfile.Parse(file, data, nil); err == nil {
			for _, r := range f.Replace {
				if r.New.Version == "" {
					take(file, r.New.Path)
				}
			}
		}
	}
	if name, ok := t.repo.Rel(cmp.Or(run.Was, run.Dir)); ok {
		use(moduleOf(name))
	}
	for dir := range loaded {
		use(moduleOf(dir))
	}
	for _, name := range names {
		if path.Base(name) != "go.work" {
			continue
		}
		file := filepath.Join(t.Path(t.repo.Root), name)
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		if f, err := modfile.ParseWork(file, data, nil); err == nil {
			for _, u := range f.Use {
				take(file, u.Path)
			}
			for _, r := range f.Replace {
				if r.New.Version == "" {
					take(file, r.New.Path)
				}
			}
		}
	}
	return func(dir string) bool { return used[moduleOf(dir)] }
}

func inVendor(name string) bool { return slices.Contains(strings.Split(path.Dir(name), "/"), "vendor") }
