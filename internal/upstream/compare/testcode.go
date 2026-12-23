package main

import (
	"cmp"
	"fmt"
	"go/ast"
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

	"golang.org/x/tools/txtar"

	"github.com/golyze/golyze/internal/upstream"
	"github.com/golyze/golyze/internal/upstream/findings"
)

// tree is a directory of test code by the path of each file.
type tree map[string][]byte

// testCode returns the Go code in the testdata directories of a module, laid out
// in as few directories to lint as possible, and those directories. Archives in
// the txtar format are unpacked.
func testCode(src upstream.Source, scope upstream.Scope) ([]findings.TestCode, tree, error) {
	trees, err := testTrees(src, scope)
	if err != nil {
		return nil, nil, err
	}
	var dirs []findings.TestCode
	files := tree{}
	version := src.Path + "@" + src.Version

	// A tree with a go.mod is a module. The others are laid out for GOPATH,
	// where packages import each other from the root of their tree. They share
	// one unless both have a directory that a package may import by its path.
	var shared []tree
	for i, name := range slices.Sorted(maps.Keys(trees)) {
		t := trees[name]
		if modules := t.modules(); len(modules) > 0 {
			at := path.Join("modules", strconv.Itoa(i))
			files.add(at, t)
			for _, m := range modules {
				dirs = append(dirs, findings.TestCode{Name: path.Join(version, name, m), Dir: path.Join(at, m)})
			}
			continue
		}
		if !t.importsItself() {
			moved := tree{}
			// ./... skips directories with the name testdata.
			moved.add(path.Join(src.Path, strings.ReplaceAll(name, "testdata", "tests")), t)
			t = moved
		}
		i := slices.IndexFunc(shared, func(s tree) bool { return !s.overlaps(t) })
		if i < 0 {
			i = len(shared)
			shared = append(shared, tree{})
		}
		shared[i].add("", t)
	}
	for i, t := range shared {
		at := path.Join("gopath", strconv.Itoa(i))
		files.add(path.Join(at, "src"), t)
		name := version
		if i > 0 {
			name = fmt.Sprintf("%s (%d)", version, i+1)
		}
		dirs = append(dirs, findings.TestCode{Name: name, Dir: path.Join(at, "src"), GOPATH: at})
	}
	return dirs, files, nil
}

// add adds the files of other below dir.
func (t tree) add(dir string, other tree) {
	for file, data := range other {
		t[path.Join(dir, file)] = data
	}
}

// testTrees returns the trees of the module, by the directory or the archive
// that they come from.
func testTrees(src upstream.Source, scope upstream.Scope) (map[string]tree, error) {
	out := map[string]tree{}
	add := func(name string, t tree) {
		if t.hasGo() {
			out[name] = t
		}
	}
	err := filepath.WalkDir(src.Dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src.Dir, name)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !d.IsDir() || d.Name() != "testdata" || !scope.Has(rel) {
			return nil
		}
		files, err := readTree(name)
		if err != nil {
			return err
		}
		sources, loose := tree{}, tree{}
		for file, data := range files {
			if inner, ok := strings.CutPrefix(file, "src/"); ok {
				sources[inner] = data
				continue
			}
			if ext := path.Ext(file); ext == ".txtar" || ext == ".txt" {
				if t := unpack(data); t != nil {
					add(path.Join(rel, strings.TrimSuffix(file, ext)), t)
					continue
				}
			}
			loose[file] = data
		}
		add(path.Join(rel, "src"), sources)
		add(rel, loose.split())
		return fs.SkipDir
	})
	return out, err
}

func readTree(dir string) (tree, error) {
	t := tree{}
	root := os.DirFS(dir)
	err := fs.WalkDir(root, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		t[name], err = fs.ReadFile(root, name)
		return err
	})
	return t, err
}

// unpack returns nil for a file that is no archive.
func unpack(data []byte) tree {
	t := tree{}
	for _, f := range txtar.Parse(data).Files {
		// A name that leads out of the archive is one of a script that expects it
		// to fail.
		if name := path.Clean(f.Name); fs.ValidPath(name) {
			t[name] = f.Data
		}
	}
	if len(t) == 0 {
		return nil
	}
	return t
}

func (t tree) hasGo() bool {
	for file := range t {
		if path.Ext(file) == ".go" {
			return true
		}
	}
	return false
}

// modules returns the directories of the modules that have Go files.
func (t tree) modules() []string {
	within := func(dir, file string) bool { return dir == "." || strings.HasPrefix(file, dir+"/") }
	var all, out []string
	for file := range t {
		if path.Base(file) == "go.mod" {
			all = append(all, path.Dir(file))
		}
	}
	has := map[string]bool{}
	for file := range t {
		if path.Ext(file) != ".go" {
			continue
		}
		module := ""
		for _, dir := range all {
			if within(dir, file) && (module == "" || module == "." || len(dir) > len(module)) {
				module = dir
			}
		}
		has[module] = true
	}
	for _, dir := range all {
		if has[dir] {
			out = append(out, dir)
		}
	}
	slices.Sort(out)
	return out
}

// importsItself reports whether a package of t imports another one of t by its
// path from the root.
func (t tree) importsItself() bool {
	dirs := map[string]bool{}
	for file := range t {
		if path.Ext(file) == ".go" {
			dirs[path.Dir(file)] = true
		}
	}
	for file, data := range t {
		if path.Ext(file) != ".go" {
			continue
		}
		// Whatever was read of a broken file counts.
		f, _ := parser.ParseFile(token.NewFileSet(), file, data, parser.ImportsOnly)
		if f == nil {
			continue
		}
		for _, spec := range f.Imports {
			if p, err := strconv.Unquote(spec.Path.Value); err == nil && dirs[p] {
				return true
			}
		}
	}
	return false
}

// overlaps reports whether both trees have files in one directory.
func (t tree) overlaps(other tree) bool {
	dirs := map[string]bool{}
	for file := range t {
		dirs[path.Dir(file)] = true
	}
	for file := range other {
		if dirs[path.Dir(file)] {
			return true
		}
	}
	return false
}

// split gives each file of a directory a directory of its own when they are no
// package together: some linters read the files in testdata one by one.
func (t tree) split() tree {
	byDir := map[string][]string{}
	for file := range t {
		if path.Ext(file) == ".go" {
			byDir[path.Dir(file)] = append(byDir[path.Dir(file)], file)
		}
	}
	out := maps.Clone(t)
	for _, files := range byDir {
		if t.isPackage(files) {
			continue
		}
		for _, file := range files {
			delete(out, file)
			out[path.Join(strings.TrimSuffix(file, ".go"), path.Base(file))] = t[file]
		}
	}
	return out
}

// isPackage reports whether files can be those of one package: they name the
// same one, and declare nothing twice.
func (t tree) isPackage(files []string) bool {
	name := ""
	declared := map[string]bool{}
	twice := false
	declare := func(id *ast.Ident) {
		if id.Name != "_" && id.Name != "init" {
			twice = twice || declared[id.Name]
			declared[id.Name] = true
		}
	}
	for _, file := range files {
		f, err := parser.ParseFile(token.NewFileSet(), file, t[file], parser.SkipObjectResolution)
		if err != nil {
			return false
		}
		if name = cmp.Or(name, f.Name.Name); strings.TrimSuffix(f.Name.Name, "_test") != strings.TrimSuffix(name, "_test") {
			return false
		}
		for _, decl := range f.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				if decl.Recv == nil {
					declare(decl.Name)
				}
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					switch spec := spec.(type) {
					case *ast.TypeSpec:
						declare(spec.Name)
					case *ast.ValueSpec:
						for _, id := range spec.Names {
							declare(id)
						}
					}
				}
			}
		}
	}
	return !twice
}
