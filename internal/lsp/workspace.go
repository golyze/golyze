package lsp

import (
	"cmp"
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
// symbolic links, or none outside of a workspace, and the directories that
// go.work replaces modules with. It reads the files itself, because no process
// may start for a module that is not trusted.
func workspaceOf(dir string) (dirs []string, replaced map[string]string) {
	file := os.Getenv("GOWORK") // go env -w cannot set it
	switch file {
	case "off":
		return nil, nil
	case "":
		for at := dir; ; at = filepath.Dir(at) {
			if _, err := os.Stat(filepath.Join(at, "go.work")); err == nil {
				file = filepath.Join(at, "go.work")
				break
			}
			if at == filepath.Dir(at) {
				return nil, nil
			}
		}
	}
	data, err := readFile(file)
	if err != nil {
		return nil, nil
	}
	work, err := modfile.ParseWork(file, data, nil)
	if err != nil {
		return nil, nil
	}
	for _, use := range work.Use {
		if at, ok := located(filepath.Dir(file), use.Path); ok {
			dirs = append(dirs, at)
		}
	}
	replaced = map[string]string{}
	replacements(filepath.Dir(file), work.Replace, replaced)
	return dirs, replaced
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

// replacements adds the modules that are replaced with a directory.
func replacements(base string, directives []*modfile.Replace, into map[string]string) {
	for _, r := range directives {
		if r.New.Version != "" {
			continue
		}
		if at, ok := located(base, r.New.Path); ok {
			into[r.Old.Path] = at
		}
	}
}

// dependencies returns the modules of its workspace that the module in root, a
// path without symbolic links, depends on, directly or not: by a requirement in
// go.mod, or by an import, which needs no requirement in a workspace. edited has
// text of open files, whose imports count too.
// scanned keeps the imports of the modules that it reads, for calls with the
// same edited.
func dependencies(root string, edited map[string][]byte, scanned map[string][]string) map[string]bool {
	uses, ofWork := workspaceOf(root)
	replaced := map[string]string{}
	paths, requires := map[string]string{}, map[string][]string{}
	listed := false
	for _, dir := range uses {
		listed = listed || dir == root
		data, err := readFile(filepath.Join(dir, "go.mod"))
		if err != nil {
			continue
		}
		mod, err := modfile.Parse("go.mod", data, nil)
		if err != nil || mod.Module == nil {
			continue
		}
		paths[mod.Module.Mod.Path] = dir
		for _, r := range mod.Require {
			requires[dir] = append(requires[dir], r.Mod.Path)
		}
		replacements(dir, mod.Replace, replaced)
	}
	maps.Copy(replaced, ofWork) // which wins over go.mod
	// Other paths under which a module of the workspace is imported.
	for path, dir := range replaced {
		if slices.Contains(uses, dir) {
			paths[path] = dir
		}
	}
	found := map[string]bool{}
	if !listed {
		return found
	}
	queue := []string{root}
	add := func(imported string) {
		if dir := provider(paths, imported); dir != "" && dir != root && !found[dir] {
			found[dir] = true
			queue = append(queue, dir)
		}
	}
	for i := 0; i < len(queue) && len(found) < len(paths); i++ {
		dir := queue[i]
		for _, path := range requires[dir] {
			add(path)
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

// provider returns the module of paths that has the imported package: of those
// whose path it starts with, the longest that has its directory, or else the
// longest, whose package can be gone.
func provider(paths map[string]string, imported string) string {
	longest := ""
	for p := imported; p != "." && p != "/"; p = path.Dir(p) {
		dir, ok := paths[p]
		if !ok {
			continue
		}
		at := filepath.Join(dir, strings.TrimPrefix(imported, p))
		if info, err := os.Stat(at); err == nil && info.IsDir() && load.ModuleRoot(at) == dir {
			return dir
		}
		longest = cmp.Or(longest, dir)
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
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return fs.SkipDir
		}
		switch name := d.Name(); {
		case path == root:
		case d.IsDir():
			if name[0] == '.' || name[0] == '_' || name == "testdata" || name == "vendor" || load.IsModuleRoot(path) {
				return fs.SkipDir
			}
		case strings.HasSuffix(name, ".go") && name[0] != '.' && name[0] != '_':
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
