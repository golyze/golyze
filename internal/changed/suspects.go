package changed

import (
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/mod/modfile"
)

// Suspects returns the directories whose files that are there only to
// type-check can be why the packages of the untyped files did not: those of
// these packages, and of what they import of the repository.
func (t *Tree) Suspects(untyped []string) ([]string, error) {
	copies := map[string]bool{}
	for name := range t.typesOnly {
		copies[path.Dir(name)] = true
	}
	if len(copies) == 0 || len(untyped) == 0 {
		return nil, nil
	}
	out, err := t.repo.git(call{}, "ls-tree", "-r", "-z", "--name-only", t.ref.Commit)
	if err != nil {
		return nil, err
	}
	modules := map[string][]string{} // directories, by module path
	for name := range strings.SplitSeq(string(out), "\x00") {
		if path.Base(name) != "go.mod" {
			continue
		}
		if data, err := os.ReadFile(filepath.Join(t.Path(t.repo.Root), name)); err == nil {
			if m := modfile.ModulePath(data); m != "" {
				modules[m] = append(modules[m], path.Dir(name))
			}
		}
	}
	seen := map[string]bool{}
	var next []string
	visit := func(dir string) {
		if !seen[dir] {
			seen[dir] = true
			next = append(next, dir)
		}
	}
	for _, file := range untyped {
		if name, ok := t.name(file); ok {
			visit(path.Dir(name))
		}
	}
	for len(next) > 0 {
		dir := next[0]
		next = next[1:]
		in := filepath.Join(t.Path(t.repo.Root), dir)
		entries, _ := os.ReadDir(in)
		for _, e := range entries {
			if path.Ext(e.Name()) != ".go" {
				continue
			}
			// With an error it still has what it read.
			f, _ := parser.ParseFile(token.NewFileSet(), filepath.Join(in, e.Name()), nil, parser.ImportsOnly)
			if f == nil {
				continue
			}
			for _, spec := range f.Imports {
				imported, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					continue
				}
				for m, rest := imported, "."; m != "."; m, rest = path.Dir(m), path.Join(path.Base(m), rest) {
					if dirs, ok := modules[m]; ok {
						for _, root := range dirs {
							visit(path.Join(root, rest))
						}
						break
					}
				}
			}
		}
	}
	maps.DeleteFunc(seen, func(dir string, _ bool) bool { return !copies[dir] })
	return slices.Sorted(maps.Keys(seen)), nil
}

// FromOther returns where t has what a path of another tree names, and any
// other string as it is.
func (t *Tree) FromOther(from *Tree, name string) string {
	if rest, ok := strings.CutPrefix(name, from.root+string(filepath.Separator)); ok {
		return t.root + string(filepath.Separator) + rest
	}
	return name
}
