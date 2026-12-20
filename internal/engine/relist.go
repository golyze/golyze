package engine

import (
	"bytes"
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/wadackel/golyze/internal/cache"
	"github.com/wadackel/golyze/internal/load"
)

// editedFiles returns the Go files whose contents changed since the
// manifest was written, when nothing else did: no directory gained or lost
// a file, and no other input (go.mod, configuration, non-Go sources)
// changed. ok is false otherwise.
func (m *manifest) editedFiles() (edited []string, ok bool) {
	for _, d := range m.Dirs {
		fi, err := os.Stat(d.Path)
		if err != nil || fi.ModTime().UnixNano() != d.MTime {
			return nil, false
		}
	}
	for _, st := range m.Files {
		fi, err := os.Stat(st.Path)
		if err != nil {
			if st.Size == -1 && errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, false
		}
		if st.Size == -1 {
			return nil, false
		}
		same := fi.Size() == st.Size && fi.ModTime().UnixNano() == st.MTime
		if same && st.MTime >= m.Written-mtimeSlack {
			b, err := os.ReadFile(st.Path)
			same = err == nil && cache.NewHasher("file").Bytes(b).Sum() == st.Hash
		}
		if same {
			continue
		}
		if !strings.HasSuffix(st.Path, ".go") {
			return nil, false
		}
		edited = append(edited, st.Path)
	}
	return edited, true
}

// sameListing reports whether go list would still describe the graph after
// the edits: each edited file belongs to a package that is not cgo and
// embeds nothing, keeps its package name, has no build constraint line
// whose old value is unknown, and the imports of each such package are the
// listed ones.
func sameListing(g *load.Graph, edited []string) bool {
	byFile := map[string][]*load.Package{}
	for _, p := range g.Packages {
		for _, f := range p.Sources {
			byFile[f] = append(byFile[f], p)
		}
	}
	fset := token.NewFileSet()
	imports := map[string][]string{}
	parsed := func(path string) ([]string, string, bool) {
		src, err := os.ReadFile(path)
		if err != nil {
			return nil, "", false
		}
		f, err := parser.ParseFile(fset, path, src, parser.ImportsOnly|parser.ParseComments)
		if err != nil {
			return nil, "", false
		}
		var paths []string
		for _, s := range f.Imports {
			paths = append(paths, strings.Trim(s.Path.Value, "`\""))
		}
		imports[path] = paths
		return paths, f.Name.Name, true
	}
	for _, path := range edited {
		pkgs := byFile[path]
		if len(pkgs) == 0 {
			return false
		}
		src, err := os.ReadFile(path)
		if err != nil || bytes.Contains(src, []byte("//go:build")) || bytes.Contains(src, []byte("// +build")) || bytes.Contains(src, []byte("//go:embed")) {
			return false
		}
		_, name, ok := parsed(path)
		if !ok {
			return false
		}
		for _, p := range pkgs {
			if p.Cgo || len(p.Embed) > 0 || p.Name != name {
				return false
			}
			var all []string
			for _, f := range p.Sources {
				paths, ok := imports[f]
				if !ok {
					if paths, _, ok = parsed(f); !ok {
						return false
					}
				}
				all = append(all, paths...)
			}
			slices.Sort(all)
			if !slices.Equal(slices.Compact(all), p.SrcImports) {
				return false
			}
		}
	}
	return true
}
