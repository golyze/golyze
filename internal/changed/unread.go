package changed

import (
	"cmp"
	"go/build"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
)

// buildExts are those of the files that the go command compiles.
var buildExts = []string{
	".go", ".c", ".cc", ".cpp", ".cxx", ".h", ".hh", ".hpp", ".hxx", ".m", ".s", ".S", ".sx",
	".f", ".F", ".for", ".f90", ".swig", ".swigcxx", ".syso",
}

// unread returns files that git ignores and the code at ref can need although
// the run on the working tree, which depended on read, did not: those in and
// below a directory of a used module that had Go files and of which it loaded
// none, as after the package there got a go.mod of its own.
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
	var left []string
	for _, name := range names {
		if dir := path.Dir(name); path.Ext(name) == ".go" && !loaded[dir] && !inVendor(name) && used(dir) {
			left = append(left, dir)
		}
	}
	slices.Sort(left)
	left = slices.Compact(left)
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
	// Where to look, with the directories of the reference: where a package
	// was, and where it is when it moved.
	at := map[string][]string{}
	for _, dir := range left {
		for _, now := range []string{dir, moves.to[dir]} {
			if now != "" {
				at[now] = append(at[now], dir)
			}
		}
	}
	var ignored []string
	for chunk := range slices.Chunk(slices.Sorted(maps.Keys(at)), 500) {
		out, err := t.repo.git(call{}, append([]string{"--literal-pathspecs", "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--"}, chunk...)...)
		if err != nil {
			return nil, err
		}
		ignored = append(ignored, strings.Split(string(out), "\x00")...)
	}
	cacheDir, cacheInRepo := t.repo.Rel(run.CacheDir)
	embeds := t.embedPatterns(at)
	var files []string
	for _, name := range ignored {
		// A cache in the repository holds copies of it.
		if name == "" || inVendor(name) || run.CacheDir != "" && cacheInRepo && strings.HasPrefix(name, cacheDir+"/") {
			continue
		}
		if slices.Contains(buildExts, path.Ext(name)) && !inHidden(name) || embedded(embeds, name) {
			files = append(files, filepath.Join(t.repo.Root, filepath.FromSlash(name)))
		}
	}
	return files, nil
}

// embedPatterns returns a function that returns the patterns of go:embed for a
// directory, from the packages that the tree has for it. It reads them when
// asked, because most directories have no ignored file that could match.
func (t *Tree) embedPatterns(at map[string][]string) func(string) []string {
	read := map[string][]string{}
	return func(dir string) []string {
		if patterns, ok := read[dir]; ok {
			return patterns
		}
		var patterns []string
		for _, was := range at[dir] {
			ctx := build.Default
			ctx.UseAllFiles = true
			// With an error it still has what it read.
			p, _ := ctx.ImportDir(filepath.Join(t.Path(t.repo.Root), was), 0)
			patterns = slices.Concat(patterns, p.EmbedPatterns, p.TestEmbedPatterns, p.XTestEmbedPatterns)
		}
		read[dir] = patterns
		return patterns
	}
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

// inHidden reports whether a file is in a directory whose name starts with a
// dot, which go takes no package from.
func inHidden(name string) bool {
	return slices.ContainsFunc(strings.Split(path.Dir(name), "/"), func(e string) bool { return len(e) > 1 && e[0] == '.' })
}

// embedded reports whether a pattern of a directory above a file names it or
// a directory that it is in.
func embedded(patterns func(string) []string, name string) bool {
	for dir := path.Dir(name); ; dir = path.Dir(dir) {
		for _, pattern := range patterns(dir) {
			pattern = strings.TrimPrefix(pattern, "all:")
			for p := name; p != dir && p != "."; p = path.Dir(p) {
				rel := p
				if dir != "." {
					rel = strings.TrimPrefix(p, dir+"/")
				}
				if ok, _ := path.Match(pattern, rel); ok {
					return true
				}
			}
		}
		if dir == "." {
			return false
		}
	}
}
