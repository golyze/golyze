package cli

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/lettercase"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
)

// wholeWorkspace returns the targets that stand for none in a directory above the
// modules of a workspace: all of them. In a module, none stay none.
func wholeWorkspace(dir string) []string {
	if load.ModuleRoot(dir) != "" || len(workspaceModules(dir)) == 0 {
		return nil
	}
	if !hidesWork(dir) {
		return []string{"work"}
	}
	var out []string
	for _, m := range modulesWithCode(dir) {
		out = append(out, below(dir, m))
	}
	return out
}

// hidesWork reports whether the target work is a path in dir, and not all modules.
func hidesWork(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, "work"))
	return !errors.Is(err, os.ErrNotExist)
}

// wholeModule returns the targets for the engine, which takes none for dir and below,
// where golyze covers all of the module.
func wholeModule(dir string, targets []string) []string {
	if len(targets) > 0 {
		return targets
	}
	module := load.ModuleRoot(dir)
	if module == "" || pathname.Same(module, dir) {
		return nil
	}
	return []string{below(dir, module)}
}

// sameScope returns the arguments with which a golyze baseline update for a module
// covers no more of it than a run in dir with these targets and rules did. The command
// runs in dir when that is in the module, and else at the root of the module.
func sameScope(dir, module string, targets, rules []string) escape.Command {
	var flags escape.Command
	if len(rules) > 0 {
		flags = flags.Flag("--rules", strings.Join(rules, ","))
	}
	from := dir
	if !pathname.Same(load.ModuleRoot(dir), module) {
		from = module
	}
	var paths []string
	for _, t := range targets {
		if t == "work" && !hidesWork(dir) {
			return flags
		}
		start, rest := cutPattern(t)
		at := start
		if !filepath.IsAbs(at) {
			at = filepath.Join(dir, start)
		}
		if _, err := os.Stat(at); err == nil { // or t is an import path, the same anywhere
			if !pathname.Same(load.ModuleRoot(at), module) {
				continue // a command for another module has it
			}
			if rest == "..." && pathname.Same(at, module) {
				return flags
			}
			if rel, err := filepath.Rel(from, at); err == nil && from != dir {
				if t = "."; rel != "." {
					t = "./" + filepath.ToSlash(rel)
				}
				if rest != "" {
					t += "/" + rest
				}
			}
		}
		paths = append(paths, t)
	}
	return flags.Paths(paths...)
}

// cutPattern cuts a target before the "..." of a pattern, after the last directory that
// it names.
func cutPattern(target string) (start, rest string) {
	i := strings.Index(target, "...")
	if i < 0 {
		return target, ""
	}
	i = strings.LastIndexAny(target[:i], `/`+string(filepath.Separator)) + 1
	return target[:i], target[i:]
}

// targetPaths returns arguments that name files, for a command in dir, by the paths
// that git, the globs of a configuration and the baseline know them by: without a
// symbolic link inside the repository, and as the disk spells them.
func targetPaths(dir string, args []string) []string {
	links := linksFrom(dir)
	out := make([]string, len(args))
	for i, arg := range args {
		if linked := linkedImport(dir, arg); linked != "" {
			to := links.without(linked)
			if to == linked {
				out[i] = arg // out of the repository
				continue
			}
			arg = to
		}
		out[i] = lettercase.Target(dir, links.without(arg))
	}
	return out
}

// linkedImport returns an import path that goes through a symbolic link inside a module
// that go loads in dir as a path from dir, and "" for any other argument.
func linkedImport(dir, arg string) string {
	start, rest := cutPattern(arg)
	name := strings.TrimSuffix(start, "/")
	if name == "" || filepath.IsAbs(name) || strings.HasPrefix(name, ".") {
		return ""
	}
	if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
		return "" // a path wins
	}
	modules := []string{load.ModuleRoot(dir)}
	if file := load.WorkFile(dir); file != "" {
		modules = append(modules, modulesOfWork(file)...)
	}
	root, below := packageIn(modules, name)
	if root == "" || pathname.Real(filepath.Join(root, below)) == filepath.Join(pathname.Real(root), below) {
		return ""
	}
	rel, err := filepath.Rel(dir, filepath.Join(root, below))
	if err != nil {
		return ""
	}
	if rel = "./" + filepath.ToSlash(rel); rest != "" {
		rel += "/" + rest
	}
	return rel
}

// packageIn returns the root of the module that has the package of an import path, and
// the directory of the package below it, or "".
func packageIn(modules []string, name string) (root, below string) {
	for _, m := range modules {
		data, err := os.ReadFile(filepath.Join(m, "go.mod"))
		if m == "" || err != nil {
			continue
		}
		below, ok := strings.CutPrefix(name, modfile.ModulePath(data)+"/")
		if !ok {
			continue
		}
		at := filepath.Join(m, filepath.FromSlash(below))
		if fi, err := os.Stat(at); err == nil && fi.IsDir() && load.ModuleRoot(at) == m {
			return m, filepath.FromSlash(below)
		}
	}
	return "", ""
}

// links are the symbolic links that matter to the arguments of a command in dir. They are
// looked up once for all arguments, as each takes following the paths of other directories.
type links struct {
	dir     string
	repo    func() string
	above   func() []spelledDir
	modules func() []changed.LinkedModule // those that the go.work for dir names by a link
}

// spelledDir is dir or a directory above it.
type spelledDir struct {
	at   string // as dir has it
	real string // without links
}

func linksFrom(dir string) links {
	repo := sync.OnceValue(func() string { return config.Repository(dir) })
	return links{
		dir:     dir,
		repo:    repo,
		above:   sync.OnceValue(func() []spelledDir { return spelledAbove(dir, repo()) }),
		modules: sync.OnceValue(func() []changed.LinkedModule { return changed.LinkedModules(dir) }),
	}
}

// without returns an argument that goes through a link to a directory of the
// repository with the path of that directory. go takes the link for a package of its
// own. Out of the repository, the directory has no other name than that of the link, and
// in a module that go.work names by a link, go refuses any other.
func (l links) without(arg string) string {
	dir := l.dir
	if arg == "" || strings.HasPrefix(arg, "...") {
		return arg // the latter is about import paths
	}
	start, rest := cutPattern(arg)
	written := filepath.Clean(start)
	if !filepath.IsAbs(written) {
		written = filepath.Join(dir, written)
	}
	fi, err := os.Stat(written)
	if err != nil {
		return arg // such as an import path
	}
	if !fi.IsDir() {
		// A file that is a link is in the package beside it.
		written, rest = filepath.Dir(written), filepath.Base(written)
	}
	real, err := filepath.EvalSymlinks(written)
	if err != nil {
		return arg
	}
	to := cmp.Or(byLinkOfWork(l.modules(), dir, real), spelledFrom(l.above(), real))
	if to == written {
		return arg
	}
	if !pathname.Within(l.repo(), real) {
		return arg
	}
	rel, err := filepath.Rel(dir, to)
	if err != nil {
		return arg
	}
	// From a directory that is a link itself, ../ leads to two places: beside the link
	// for go, and beside where it leads for whoever opens the path.
	if pathname.Real(filepath.Join(pathname.Real(dir), rel)) != real {
		rel = to
	}
	if rel = filepath.ToSlash(rel); rel != "." && filepath.IsLocal(rel) {
		rel = "./" + rel
	}
	if rest == "" {
		return rel
	}
	return rel + "/" + rest
}

// byLinkOfWork returns the path by which go knows real, a directory without symbolic
// links, when its module is one of modules, those that the go.work for dir names by a
// link, and else "". In the module's own directory, go refuses the link too.
func byLinkOfWork(modules []changed.LinkedModule, dir, real string) string {
	module := load.ModuleRoot(real)
	for _, m := range modules {
		if in, ok := pathname.Below(m.Dir, real); ok && module == m.Dir && load.ModuleRoot(dir) != m.Dir {
			return filepath.Join(m.Link, in)
		}
	}
	return ""
}

// spelledAbove returns the directories from the top of the repository to the root of the
// file system, the top being the highest one above dir that leads into it.
func spelledAbove(dir, repo string) []spelledDir {
	var out []spelledDir
	top := 0
	for at := dir; ; at = filepath.Dir(at) {
		out = append(out, spelledDir{at, pathname.Real(at)})
		if at == filepath.Dir(at) {
			return out[top:]
		}
		if pathname.Within(repo, out[len(out)-1].real) {
			top = len(out) - 1
		}
	}
}

// spelledFrom returns real, a directory without symbolic links, with the links that
// dir was entered through: go refuses a path that does not start as its own does. That
// leaves out a link inside the repository, which has no name of its own.
func spelledFrom(above []spelledDir, real string) string {
	for _, d := range above {
		if rel, ok := pathname.Below(d.real, real); ok {
			return filepath.Join(d.at, rel)
		}
	}
	return real
}
