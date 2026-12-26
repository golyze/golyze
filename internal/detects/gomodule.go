package detects

import (
	"go/build"
	"go/version"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/load"
)

// GoModule is what the Go rules of a module detect.
type GoModule struct {
	Hash string
	// Files and Dirs are what it was read from.
	Files []File
	Dirs  []Dir
	// Embeds are the go:embed patterns of the packages that it was read from.
	Embeds []Embed
}

// Embed is a go:embed pattern and the directory of its package.
type Embed struct{ Dir, Pattern string }

// File is a file as it was read.
type File struct {
	Path string
	Info fs.FileInfo // from before it was read, nil for one that cannot be read
	Data []byte
}

// Dir is a directory, as it was before its entries were read.
type Dir struct {
	Path string
	Info fs.FileInfo
}

// source is a module whose code is in the repository: the one with the rules, or
// one that it replaces by a directory.
type source struct{ path, dir, name string }

type reading struct {
	GoModule
	text    func(path string, data []byte) []byte
	sources []source
	seen    map[string]bool
	// imported are the sources, by name, with a package that another one imports.
	imported map[string]bool
	// parts are what the hash is made of, by a name without the place of the
	// module on this machine.
	parts map[string]string
}

// ReadGoModule reads the module in dir. What counts is every Go file but tests,
// whatever system or build tags it is for, so that the hash is the same on every
// machine; what those files embed; the files of other languages beside them; and
// the packages that they import from a directory that a replace directive names.
//
// The versions of go.mod do not count: a bot that updates dependencies cannot ask
// anybody. A replace directive does, but for the version that it puts in place. Of
// the go line, only what it says about loops counts, for the same reason.
func ReadGoModule(dir string) GoModule {
	return ReadGoModuleAs(dir, func(_ string, data []byte) []byte { return data })
}

// ReadGoModuleAs is ReadGoModule as if each file had what text returns for it.
func ReadGoModuleAs(dir string, text func(path string, data []byte) []byte) GoModule {
	r := &reading{text: text, seen: map[string]bool{}, imported: map[string]bool{}, parts: map[string]string{}}
	// WalkDir does not go into a symbolic link.
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	r.goMod(dir)
	r.walk(r.sources[0])
	// As it is before the walks below, so that the order of the lines in go.mod
	// does not matter.
	imported := maps.Clone(r.imported)
	for _, s := range r.sources[1:] {
		// One that nothing here imports is there for a dependency. The repository
		// around the rules is not: every change to its code would count.
		if around := strings.HasPrefix(dir, s.dir+string(filepath.Separator)); !around && !imported[s.name] {
			r.walk(s)
		}
	}
	var all []string
	for _, name := range slices.Sorted(maps.Keys(r.parts)) {
		all = append(all, name, r.parts[name])
	}
	r.Hash = sum(append(all, "go rules")...)
	return r.GoModule
}

// Read reads a file.
func Read(name string) File {
	info, err := os.Stat(name)
	if err != nil {
		return File{Path: name}
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return File{Path: name}
	}
	return File{name, info, data}
}

func (r *reading) read(name string) string {
	f := Read(name)
	r.Files = append(r.Files, f)
	return string(r.text(name, f.Data))
}

// goMod finds the sources in the go.mod of the rules.
func (r *reading) goMod(dir string) {
	name := filepath.Join(dir, "go.mod")
	data := r.read(name)
	r.sources = []source{{dir: dir, name: "."}}
	f, err := modfile.Parse(name, []byte(data), nil)
	if err != nil || f.Module == nil {
		r.parts["go.mod"] = data
		return
	}
	r.sources[0].path = f.Module.Mod.Path
	r.language(".", f)
	for _, rep := range f.Replace {
		// One for a version wins over one for all versions, so no two may share
		// a name here.
		old := "replace " + rep.Old.Path + "@" + rep.Old.Version
		if rep.New.Version != "" {
			r.parts[old] = "module " + rep.New.Path
			continue
		}
		to := filepath.FromSlash(rep.New.Path)
		if !filepath.IsAbs(to) {
			to = filepath.Join(dir, to)
		}
		if real, err := filepath.EvalSymlinks(to); err == nil {
			to = real
		}
		r.sources = append(r.sources, source{rep.Old.Path, to, old})
		mod := filepath.Join(to, "go.mod")
		if f, err := modfile.ParseLax(mod, []byte(r.read(mod)), nil); err == nil {
			r.language(old, f)
		}
		r.parts[old] = "a directory"
		if rep.Old.Version != "" {
			// Another required version leaves the directory out.
			for _, req := range f.Require {
				if req.Mod.Path == rep.Old.Path {
					r.parts[old] += " for " + req.Mod.Version
				}
			}
		}
	}
}

// walk reads the packages of a source, without those that only an import reaches.
func (r *reading) walk(in source) {
	_ = filepath.WalkDir(in.dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if name != in.dir {
			if load.SkippedDir(d.Name()) {
				return fs.SkipDir
			}
			if load.IsModuleRoot(name) {
				return fs.SkipDir
			}
		}
		r.pkg(in, name)
		return nil
	})
}

// language notes when the go line of a source makes the iterations of a loop
// share their variables, which can leave a rule with the last one only.
func (r *reading) language(name string, f *modfile.File) {
	if f.Go == nil || version.Compare(version.Lang("go"+f.Go.Version), "go1.22") < 0 {
		r.parts["language "+name] = "loops share variables"
	}
}

// anyBuild takes the files of every system and with any build tag.
func anyBuild() *build.Context {
	ctxt := build.Default
	ctxt.UseAllFiles, ctxt.CgoEnabled = true, true
	return &ctxt
}

// pkg reads the package in a directory of a source, and those that it imports from
// a source.
func (r *reading) pkg(in source, dir string) {
	id := in.name + "\x00" + dir
	if r.seen[id] {
		return
	}
	r.seen[id] = true
	r.lookIn(dir)
	// With a go.mod on the way to it, go takes the package from another module.
	for d := dir; d != in.dir && len(d) > len(in.dir); d = filepath.Dir(d) {
		r.lookIn(d)
		if load.IsModuleRoot(d) {
			r.parts[r.nameOf(in, d, "go.mod")] = "another module"
		}
	}
	p, _ := anyBuild().ImportDir(dir, 0)
	if p == nil {
		return
	}
	names := slices.Concat(p.GoFiles, p.CgoFiles, p.IgnoredGoFiles, p.InvalidGoFiles, p.CFiles, p.CXXFiles, p.MFiles, p.HFiles, p.FFiles, p.SFiles, p.SwigFiles, p.SwigCXXFiles, p.SysoFiles, p.IgnoredOtherFiles)
	if len(p.CgoFiles) > 0 {
		names = append(names, filesIn(dir)...) // C code can include a file with any name
	}
	names = slices.DeleteFunc(names, func(name string) bool { return strings.HasSuffix(name, "_test.go") })
	source := len(names)
	for _, pattern := range p.EmbedPatterns {
		r.Embeds = append(r.Embeds, Embed{dir, strings.TrimPrefix(pattern, "all:")})
		r.lookFor(dir, strings.TrimPrefix(pattern, "all:"))
		embedded, err := load.ResolveEmbed(dir, []string{pattern})
		if err != nil {
			r.parts[r.nameOf(in, dir, "embed "+pattern)] = "no file"
		}
		names = append(names, embedded...)
	}
	for i, name := range names {
		id := r.nameOf(in, dir, name)
		if _, ok := r.parts[id]; !ok {
			r.parts[id] = r.read(filepath.Join(dir, filepath.FromSlash(name)))
			if i < source && !strings.Contains(r.parts[id], "\x00") {
				// Git can check source out with these. An embedded file is
				// another one with them.
				r.parts[id] = strings.ReplaceAll(r.parts[id], "\r\n", "\n")
			}
		}
	}
	for _, imp := range p.Imports {
		for _, from := range r.sourcesOf(imp) {
			r.imported[from.name] = true
			r.pkg(from, filepath.Join(from.dir, filepath.FromSlash(strings.TrimPrefix(imp, from.path))))
		}
	}
}

func filesIn(dir string) []string {
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() && name != ".DS_Store" && !strings.HasSuffix(name, "~") && !strings.HasSuffix(name, ".swp") {
			out = append(out, name)
		}
	}
	return out
}

// lookIn notes that the names in a directory were read, or are about to be.
func (r *reading) lookIn(dir string) {
	if slices.ContainsFunc(r.Dirs, func(d Dir) bool { return d.Path == dir }) {
		return
	}
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		r.Dirs = append(r.Dirs, Dir{dir, info})
	}
}

// lookFor notes the directories in which a file can appear that an embed pattern
// names, also those without one now.
func (r *reading) lookFor(dir, pattern string) {
	files := os.DirFS(dir)
	for p := pattern; p != "." && p != "/"; p = path.Dir(p) {
		found, _ := fs.Glob(files, p)
		for _, name := range found {
			_ = fs.WalkDir(files, name, func(name string, d fs.DirEntry, err error) error {
				if err != nil || !d.IsDir() {
					return nil
				}
				r.lookIn(filepath.Join(dir, filepath.FromSlash(name)))
				if p != pattern {
					return fs.SkipDir
				}
				return nil
			})
		}
	}
}

func (r *reading) nameOf(in source, dir, name string) string {
	rel, err := filepath.Rel(in.dir, dir)
	if err != nil {
		rel = dir
	}
	return "file " + in.name + "/" + path.Join(filepath.ToSlash(rel), name)
}

// sourcesOf returns the sources that can have a package. Which one does depends on
// the versions that go selects, so all of them count.
func (r *reading) sourcesOf(pkg string) []source {
	var out []source
	for _, s := range r.sources {
		if s.path != "" && (pkg == s.path || strings.HasPrefix(pkg, s.path+"/")) {
			out = append(out, s)
		}
	}
	return out
}
