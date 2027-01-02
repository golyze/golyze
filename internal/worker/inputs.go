package worker

import (
	"fmt"
	"go/build"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
)

// ruleModule is a module of Go rules.
type ruleModule struct{ path, dir string }

// inputs are the files of a build outside the module cache, as they were when the key
// was made of them.
type inputs struct {
	text map[string][]byte // by path
	// compiled has the path in text of the files that the compiler reads, by the path
	// that the go command has for them. Files of packages with cgo or assembly are
	// missing.
	compiled map[string]string
}

// readInputs reads what a build of the rule modules reads outside the module
// cache: the modules themselves, the files their packages embed, and the
// packages they import from modules that a replace directive takes from a
// directory, given in replaced (see replacedDirs). Unless seen is nil, it gets the stamps of
// the files and of their directories.
//
// It reads the packages used and not the whole directory: a rule module can
// import a package of the repository it checks, and a key over the
// repository would build golyze again after every edit.
func readInputs(rules []ruleModule, replaced map[string][]string, settings goSettings, seen *stamps) (*inputs, error) {
	in := &inputs{text: map[string][]byte{}, compiled: map[string]string{}}
	read := func(name string) error {
		if _, ok := in.text[name]; ok {
			return nil
		}
		if seen != nil {
			seen.add(name)
		}
		b, err := os.ReadFile(name)
		in.text[name] = b
		return err
	}
	var queue []string
	real := map[string]string{} // the directories of the modules without links
	for _, m := range rules {
		real[m.dir] = pathname.Real(m.dir)
		names, err := ruleFiles(m.dir, seen)
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			if err := read(n); err != nil {
				return nil, err
			}
			if strings.HasSuffix(n, ".go") {
				queue = append(queue, filepath.Dir(n))
			}
		}
	}
	ctxt := buildContext(settings)
	done := map[string]bool{}
	for len(queue) > 0 {
		dir := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if done[dir] {
			continue
		}
		done[dir] = true
		if seen != nil {
			seen.addGoFiles(dir)
		}
		p := packageInputs(ctxt, dir)
		for _, n := range slices.Concat(p.compiled, p.others) {
			if err := read(n); err != nil {
				return nil, err
			}
		}
		if len(p.others) == 0 {
			for _, n := range p.compiled {
				in.compiled[goName(n, real)] = n
			}
		}
		for _, path := range p.imports {
			// A package behind a symbolic link, which ruleFiles does not
			// follow: the link can lead to the whole repository.
			for _, m := range rules {
				if inModule(path, m.path) {
					queue = append(queue, packageDir(path, m.path, m.dir))
				}
			}
			mod, dirs := moduleOf(path, replaced)
			var missing []error
			for _, to := range dirs {
				if err := read(filepath.Join(to, "go.mod")); err != nil {
					missing = append(missing, fmt.Errorf("module %s: %w", mod, err))
				}
				queue = append(queue, packageDir(path, mod, to))
			}
			// go does not ask for the directory of a version that the build lacks.
			if len(missing) > 0 && len(missing) == len(dirs) {
				return nil, missing[0]
			}
		}
	}
	return in, nil
}

// goName is the name that the go command has for a file of a package: go.work has the
// directories of the rule modules without links, which real has.
func goName(name string, real map[string]string) string {
	to := name
	// A module below another one sorts behind it.
	for _, dir := range slices.Sorted(maps.Keys(real)) {
		if rel, ok := pathname.Below(dir, name); ok {
			to = filepath.Join(real[dir], rel)
		}
	}
	return to
}

func (in *inputs) hash(h io.Writer) {
	for _, n := range slices.Sorted(maps.Keys(in.text)) {
		fmt.Fprintf(h, "%s\x00%d\x00", n, len(in.text[n]))
		_, _ = h.Write(in.text[n])
	}
}

// buildContext selects files as the go command does for a build with settings on
// this machine.
func buildContext(settings goSettings) *build.Context {
	ctxt := build.Default
	ctxt.GOOS, ctxt.GOARCH = runtime.GOOS, runtime.GOARCH
	if v := settings["CGO_ENABLED"]; v != "" {
		ctxt.CgoEnabled = v != "0"
	}
	return &ctxt
}

// packageFiles are the files that a build of a package reads, and what it imports.
type packageFiles struct {
	compiled []string // Go files without cgo, and embedded ones
	others   []string
	imports  []string
}

// packageInputs returns the files of the package in dir, with those that only another Go
// than golyze's may select. A directory the go command would refuse gives what can be
// told: the build reports the error.
func packageInputs(ctxt *build.Context, dir string) packageFiles {
	p, _ := ctxt.ImportDir(dir, 0)
	if p == nil {
		return packageFiles{}
	}
	files := filesOf(p, dir)
	var unsure []string
	for _, name := range slices.Concat(p.IgnoredGoFiles, p.IgnoredOtherFiles) {
		alone, _ := only(ctxt, name).ImportDir(dir, 0)
		if alone != nil && slices.ContainsFunc(alone.AllTags, ofGo) {
			unsure = append(unsure, name)
		}
	}
	if len(unsure) == 0 {
		return files
	}
	all := only(ctxt, unsure...)
	all.UseAllFiles = true
	if p, _ = all.ImportDir(dir, 0); p != nil {
		more := filesOf(p, dir)
		files.compiled = append(files.compiled, more.compiled...)
		files.others = append(files.others, more.others...)
		files.imports = append(files.imports, more.imports...)
	}
	return files
}

// ofGo reports whether the Go of the build decides about a build tag, which golyze does
// not ask: a run without changes starts no go command. The tags of releases, experiments
// and processor levels have a dot. Without a C compiler, go turns cgo off.
func ofGo(tag string) bool { return strings.Contains(tag, ".") || tag == "cgo" }

// only is ctxt for a directory that has no other files than names.
func only(ctxt *build.Context, names ...string) *build.Context {
	c := *ctxt
	c.ReadDir = func(dir string) ([]fs.FileInfo, error) {
		var infos []fs.FileInfo
		for _, name := range names {
			info, err := os.Lstat(filepath.Join(dir, name))
			if err != nil {
				return nil, err
			}
			infos = append(infos, info)
		}
		return infos, nil
	}
	return &c
}

// filesOf are the files that go/build selected in dir.
func filesOf(p *build.Package, dir string) packageFiles {
	at := func(names ...[]string) (files []string) {
		for _, n := range slices.Concat(names...) {
			files = append(files, filepath.Join(dir, filepath.FromSlash(n)))
		}
		return files
	}
	embedded, _ := load.ResolveEmbed(dir, p.EmbedPatterns)
	return packageFiles{
		compiled: at(p.GoFiles, p.InvalidGoFiles, embedded),
		others:   at(p.CgoFiles, p.CFiles, p.CXXFiles, p.MFiles, p.HFiles, p.FFiles, p.SFiles, p.SwigFiles, p.SwigCXXFiles, p.SysoFiles),
		imports:  p.Imports,
	}
}

// moduleOf finds the replaced module that provides the import path, and its
// directories.
func moduleOf(path string, replaced map[string][]string) (mod string, dirs []string) {
	for m, d := range replaced {
		if inModule(path, m) && len(m) > len(mod) {
			mod, dirs = m, d
		}
	}
	return mod, dirs
}

// inModule reports whether the module mod can have the package path.
func inModule(path, mod string) bool {
	return path == mod || strings.HasPrefix(path, mod+"/")
}

// packageDir returns the directory of the package path of the module mod in dir.
func packageDir(path, mod, dir string) string {
	return filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(path, mod)))
}
