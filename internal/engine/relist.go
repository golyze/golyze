package engine

import (
	"bytes"
	"cmp"
	"encoding/gob"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/load"
)

// editedFiles returns the Go files whose contents changed since the
// manifest was written, when nothing else did: no directory gained or lost
// a file, no name in PATH leads to another program, and no other input
// (go.mod, configuration, non-Go sources) changed. ok is false otherwise. A directory whose modification time
// changed still counts as unchanged when it holds the names it held, as
// after an editor or an agent saves a file by renaming a temporary file
// over it; names returns the previous run's names of each directory.
func (m *manifest) editedFiles(names func() map[string]cache.Key) (edited []string, ok bool) {
	if !m.sameCacheDir() {
		return nil, false
	}
	var prevNames map[string]cache.Key
	for _, d := range m.Dirs {
		fi, err := os.Stat(d.Path)
		if err != nil {
			return nil, false
		}
		if modeOf(fi, 0o755) != d.Mode {
			return nil, false
		}
		if fi.ModTime().UnixNano() == d.MTime {
			continue
		}
		if prevNames == nil {
			if prevNames = names(); prevNames == nil {
				return nil, false
			}
		}
		k, ok := prevNames[d.Path]
		if !ok {
			return nil, false
		}
		entries, err := os.ReadDir(d.Path)
		if err != nil || dirNamesKey(entries) != k {
			return nil, false
		}
	}
	for _, st := range m.Files {
		fi, err := os.Stat(st.Path)
		if err != nil {
			if st.holdsWithout(err) {
				continue
			}
			return nil, false
		}
		if st.Size < 0 || modeOf(fi, 0o644) != st.Mode {
			return nil, false
		}
		same := st.holds(fi)
		if same && st.MTime >= m.Written-mtimeSlack {
			b, err := os.ReadFile(st.Path)
			same = err == nil && contentHash(b) == st.Hash
		}
		if same {
			continue
		}
		if !strings.HasSuffix(st.Path, ".go") {
			return nil, false
		}
		edited = append(edited, st.Path)
	}
	return edited, m.samePrograms()
}

// constraintHeader hashes the text before the package clause of a Go file
// that has a build constraint line: go list includes the file or not by
// that text alone, under one environment. It is the zero key for a file
// without such a line. Comparing only the constraint lines would miss a
// "// +build" line that an edit moves out of the header, or the blank line
// it needs after it.
func constraintHeader(src []byte) cache.Key {
	if !bytes.Contains(src, []byte("//go:build")) && !bytes.Contains(src, []byte("// +build")) {
		return cache.Key{}
	}
	h := cache.NewHasher("header")
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.PackageClauseOnly)
	if err != nil {
		return h.Bytes(src).Sum()
	}
	return h.Bytes(src[:fset.Position(f.Package).Offset]).Sum()
}

// embedLines hashes the //go:embed lines of a Go file, which name the
// files go list embeds in its package, or is the zero key for a file
// without one. It finds them as go/build does, in a file that imports embed
// and by its tokens: the text of a line stays the same when the comment or
// the string around it goes away.
func embedLines(src []byte) cache.Key {
	if !bytes.Contains(src, []byte("//go:embed")) {
		return cache.Key{}
	}
	h := cache.NewHasher("embed")
	f, err := parser.ParseFile(token.NewFileSet(), "", src, parser.ImportsOnly)
	if err != nil {
		return h.Bytes(src).Sum()
	}
	if !slices.ContainsFunc(f.Imports, func(s *ast.ImportSpec) bool { return strings.Trim(s.Path.Value, "`\"") == "embed" }) {
		return cache.Key{}
	}
	found := false
	var s scanner.Scanner
	s.Init(token.NewFileSet().AddFile("", -1, len(src)), src, nil, scanner.ScanComments)
	for {
		_, tok, text := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.COMMENT && strings.HasPrefix(text, "//go:embed") {
			h.String(text)
			found = true
		}
	}
	if !found {
		return cache.Key{}
	}
	return h.Sum()
}

// listingText is what go list reads of a Go file besides its imports and
// package name: its constraint header and its //go:embed lines.
type listingText struct {
	Constraint, Embed cache.Key
}

func readListingText(path string, src []byte) listingText {
	if !strings.HasSuffix(path, ".go") {
		return listingText{}
	}
	return listingText{constraintHeader(src), embedLines(src)}
}

// nameStamp is the key of the names in one directory.
type nameStamp struct {
	Path  string
	Names cache.Key
}

// dirNamesKey hashes the names and types of a directory's entries.
func dirNamesKey(entries []fs.DirEntry) cache.Key {
	h := cache.NewHasher("dir")
	for _, e := range entries {
		h.String(e.Name()).Int(int64(e.Type()))
	}
	return h.Sum()
}

// readDirNames returns the directory names stored under k, or nil.
func readDirNames(store *cache.Store, k cache.Key) map[string]cache.Key {
	if k == (cache.Key{}) {
		return nil
	}
	b, ok := store.Get(cache.DirNames, k)
	if !ok {
		return nil
	}
	var ns []nameStamp
	if gob.NewDecoder(bytes.NewReader(b)).Decode(&ns) != nil {
		return nil
	}
	m := make(map[string]cache.Key, len(ns))
	for _, n := range ns {
		m[n.Path] = n.Names
	}
	return m
}

// headerStamp is the listing text of one file.
type headerStamp struct {
	Path string
	Text listingText
}

// readHeaders returns the listing texts stored under k, nonzero only.
func readHeaders(store *cache.Store, k cache.Key) map[string]listingText {
	if k == (cache.Key{}) {
		return nil
	}
	b, ok := store.Get(cache.Headers, k)
	if !ok {
		return nil
	}
	var hs []headerStamp
	if gob.NewDecoder(bytes.NewReader(b)).Decode(&hs) != nil {
		return nil
	}
	m := make(map[string]listingText, len(hs))
	for _, h := range hs {
		m[h.Path] = h.Text
	}
	return m
}

// sameListing reports whether go list would still describe the graph after
// the edits: each edited file belongs to a package that is not cgo, keeps
// its package name and the //go:embed lines the previous run recorded in
// headers, has no build constraint line or the text before its package
// clause recorded there, and the imports of each such package are the
// listed ones. Or go left the file out, its text before the package
// clause is the recorded one, and its imports do not matter with these tags. A
// package that go has an error for at a position is listed again: the edit can
// move it. The files a package embeds are stamped like its sources. texts maps
// files to those that hold their text (see edited).
func sameListing(g *load.Graph, edited []string, headers map[string]listingText, texts map[string]string, tags []string) bool {
	byFile := map[string][]*load.Package{}
	byDir := map[string]*load.Package{} // those whose tests are not read
	hasPackage, leftOut := map[string]bool{}, map[string]bool{}
	for _, p := range g.Packages {
		hasPackage[p.Dir] = true
		for _, f := range p.Ignored {
			leftOut[f] = true
		}
		if p.Untested {
			byDir[p.Dir] = p
		}
		for _, f := range p.Sources {
			byFile[f] = append(byFile[f], p)
		}
	}
	fset := token.NewFileSet()
	imports := map[string][]string{}
	parsed := func(path string) ([]string, string, bool) {
		src, err := os.ReadFile(cmp.Or(texts[path], path))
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
		if untested := byDir[filepath.Dir(path)]; len(pkgs) == 0 && untested != nil && strings.HasSuffix(path, "_test.go") && untested.AcceptsTest(cmp.Or(texts[path], path)) {
			continue
		}
		src, err := os.ReadFile(cmp.Or(texts[path], path))
		if err != nil {
			return false
		}
		now, was := readListingText(path, src), headers[path]
		if len(pkgs) == 0 {
			// go left it out, or has no package in its directory because it left out
			// every file there. LeavesOut alone does not tell that it does so again: a
			// newer go meets constraints that the one golyze was built with does not.
			if texts[path] == "" && (leftOut[path] || !hasPackage[filepath.Dir(path)]) && now.Constraint == was.Constraint && load.LeavesOut(g.GoEnv, tags, path) {
				continue
			}
			return false
		}
		// The file was listed, so it stays in when it has no constraint now.
		if now.Embed != was.Embed || now.Constraint != (cache.Key{}) && now.Constraint != was.Constraint {
			return false
		}
		_, name, ok := parsed(path)
		if !ok {
			return false
		}
		for _, p := range pkgs {
			if p.Cgo || p.Name != name || len(p.Refusals) > 0 {
				return false
			}
			// What the package passes to its importers then has the line of the import.
			if slices.ContainsFunc(p.Imports, func(d *load.Package) bool { return len(d.Sources) == 0 }) {
				return false
			}
			// Where go found several package names, an edit can change which
			// one go picks, also when the name here was corrected.
			if under := g.ByID[p.ForTest]; len(p.Invalid) > 0 || under != nil && len(under.Invalid) > 0 {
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
