package lsp

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/mod/modfile"
	modpath "golang.org/x/mod/module"

	"github.com/golyze/golyze/internal/load"
)

// readFile reads a regular file of a sensible size. The server reads files of
// modules that are not trusted, where a link to a device or a pipe would fill
// its memory or never end.
func readFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 16<<20 {
		return nil, fmt.Errorf("%s is no file that golyze reads", path)
	}
	return os.ReadFile(path)
}

// workspaceOf returns the modules of the workspace that go uses in dir, without
// symbolic links, and the directories that go.work replaces modules with. Outside of a
// workspace, found is false. It reads the files itself, because no process
// may start for a module that is not trusted.
func workspaceOf(dir string) (dirs []string, replaced map[modpath.Version]string, found bool) {
	file := load.WorkFile(dir)
	if file == "" {
		return nil, nil, false
	}
	data, err := readFile(file)
	if err != nil {
		return nil, nil, true
	}
	work, err := modfile.ParseWork(file, data, nil)
	if err != nil {
		return nil, nil, true
	}
	for _, use := range work.Use {
		if at, ok := located(filepath.Dir(file), use.Path); ok {
			dirs = append(dirs, at)
		}
	}
	replaced = map[modpath.Version]string{}
	replacements(filepath.Dir(file), work.Replace, replaced)
	return dirs, replaced, true
}

// located returns the directory that a path names in a file of base, without
// symbolic links.
func located(base, path string) (string, bool) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	at, err := filepath.EvalSymlinks(path)
	return at, err == nil
}

// replacements adds the modules that are replaced with a directory. One path can have a
// directory for each version, and one for all others.
func replacements(base string, directives []*modfile.Replace, into map[modpath.Version]string) {
	for _, r := range directives {
		if r.New.Version != "" {
			continue
		}
		if at, ok := located(base, r.New.Path); ok {
			into[r.Old] = at
		}
	}
}

// modulesFor returns the modules that go takes from directories for a check of the
// module in root, a path without symbolic links: the main ones, which are those of its
// workspace or it alone, and those that a replace directive of one names. Of several for
// one path, go takes one, and only a run of go tells which.
// Without root among the main ones, go does not load it.
func modulesFor(root string) (mains []string, replaced map[modpath.Version]string) {
	mains, ofWork, found := workspaceOf(root)
	if !found {
		mains = []string{root}
	}
	replaced = map[modpath.Version]string{}
	for _, dir := range mains {
		if mod := goMod(dir); mod != nil {
			replacements(dir, mod.Replace, replaced)
		}
	}
	// go.work wins over go.mod, for every version when it names none.
	maps.DeleteFunc(replaced, func(old modpath.Version, _ string) bool {
		_, all := ofWork[modpath.Version{Path: old.Path}]
		return all
	})
	maps.Copy(replaced, ofWork)
	return mains, replaced
}

// goMod returns the go.mod of the module in dir, or nil.
func goMod(dir string) *modfile.File {
	data, err := readFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return nil
	}
	mod, err := modfile.Parse("go.mod", data, nil)
	if err != nil || mod.Module == nil {
		return nil
	}
	return mod
}

// dependencies returns the modules in directories that the module in root, a path
// without symbolic links, depends on, directly or not: by a requirement in go.mod, or in
// a workspace by an import, which needs no requirement there. edited has text of open
// files, whose imports count too.
// scanned keeps the imports of the modules that it reads, for calls with the
// same edited.
func dependencies(root string, edited map[string][]byte, scanned map[string][]string) map[string]bool {
	mains, replaced := modulesFor(root)
	found := map[string]bool{}
	if !slices.Contains(mains, root) || len(mains) == 1 && len(replaced) == 0 {
		return found
	}
	paths, requires := map[string][]string{}, map[string][]string{}
	read := func(dir string) (path string) {
		mod := goMod(dir)
		if mod == nil {
			return ""
		}
		if requires[dir] == nil {
			for _, r := range mod.Require {
				requires[dir] = append(requires[dir], r.Mod.Path)
			}
		}
		return mod.Module.Mod.Path
	}
	for _, dir := range mains {
		if path := read(dir); path != "" {
			paths[path] = []string{dir}
		}
	}
	for old, dir := range replaced {
		// go takes a main module over a replaced one.
		if dirs := paths[old.Path]; len(dirs) == 0 || !slices.Contains(mains, dirs[0]) {
			paths[old.Path] = append(dirs, dir)
			read(dir)
		}
	}
	queue := []string{root}
	add := func(imported string) {
		for _, dir := range provider(paths, imported) {
			if dir != root && !found[dir] {
				found[dir] = true
				queue = append(queue, dir)
			}
		}
	}
	for i := 0; i < len(queue); i++ {
		dir := queue[i]
		for _, path := range requires[dir] {
			add(path)
		}
		if len(mains) == 1 || !slices.Contains(mains, dir) {
			continue
		}
		imported, ok := scanned[dir]
		if !ok {
			imported = imports(dir, edited)
			scanned[dir] = imported
		}
		for _, path := range imported {
			add(path)
		}
	}
	return found
}

// provider returns the directories of the module that has the imported package: of those
// whose path it starts with, the longest that has its directory, or else the
// longest, whose package can be gone.
func provider(paths map[string][]string, imported string) []string {
	var longest []string
	for p := imported; p != "." && p != "/"; p = path.Dir(p) {
		dirs := paths[p]
		for _, dir := range dirs {
			at := filepath.Join(dir, strings.TrimPrefix(imported, p))
			if info, err := os.Stat(at); err == nil && info.IsDir() && load.ModuleRoot(at) == dir {
				return dirs
			}
		}
		if longest == nil {
			longest = dirs
		}
	}
	return longest
}

// imports returns the imports of the Go files of the module in root.
func imports(root string, edited map[string][]byte) []string {
	found := map[string]bool{}
	read := func(name string, src []byte) {
		f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
		if err != nil && f == nil {
			return
		}
		for _, spec := range f.Imports {
			if path, err := strconv.Unquote(spec.Path.Value); err == nil {
				found[path] = true
			}
		}
	}
	_ = load.WalkListed(root, root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && isGo(path) && !strings.ContainsAny(d.Name()[:1], "._") {
			if src, err := readFile(path); err == nil {
				read(path, src)
			}
		}
		return nil
	})
	for path, text := range edited {
		if load.ModuleRoot(filepath.Dir(path)) == root {
			read(path, text)
		}
	}
	return slices.Sorted(maps.Keys(found))
}
