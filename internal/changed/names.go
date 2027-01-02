package changed

import (
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// gitNames are the names of the index as a tree, for a file system that finds a
// file by more than one name.
type gitNames struct {
	files map[string]bool
	in    map[string]map[string]bool // the names in each directory
	is    sync.Map                   // what find returned, by its argument
	// composes reports whether git composes the letters of names that are not in the index.
	composes func() bool
}

// spelled returns a name relative to the working tree's top as git spells it. A
// file system that ignores letter case can have another spelling than the index,
// which git does not take for a change, and git composes the letters of names that
// macOS can list decomposed, also of files that it does not track yet.
func (r *Repo) spelled(name string) string {
	r.namesOnce.Do(func() {
		composes := sync.OnceValue(func() bool { return r.tryAsk("config", "--type=bool", "core.precomposeunicode") == "true" })
		if r.tryAsk("config", "--type=bool", "core.ignorecase") != "true" && !composes() {
			return
		}
		out, err := r.git(call{}, "ls-files", "-z")
		if err != nil {
			return
		}
		r.names = &gitNames{files: map[string]bool{}, in: map[string]map[string]bool{}, composes: composes}
		for file := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
			r.names.files[file] = true
			for at := file; at != "."; at = path.Dir(at) {
				dir := path.Dir(at)
				if r.names.in[dir][path.Base(at)] {
					break
				}
				if r.names.in[dir] == nil {
					r.names.in[dir] = map[string]bool{}
				}
				r.names.in[dir][path.Base(at)] = true
			}
		}
	})
	if r.names == nil || r.names.files[name] || r.names.in[name] != nil {
		return name
	}
	known, ok := r.names.is.Load(name)
	if !ok {
		known, _ = r.names.is.LoadOrStore(name, r.names.find(r.Root, name))
	}
	return known.(string)
}

func (g *gitNames) find(root, name string) string {
	parts := strings.Split(name, "/")
	at := "."
	for i, part := range parts {
		if !g.in[at][part] {
			other := g.otherName(root, at, part)
			if other == "" {
				rest := path.Join(parts[i:]...)
				if !isASCII(rest) && g.composes() {
					rest = norm.NFC.String(rest)
				}
				return path.Join(at, rest)
			}
			part = other
		}
		at = path.Join(at, part)
	}
	return at
}

// otherName returns the name that git has in a directory for the file that is there
// under a name that git does not have, or "".
func (g *gitNames) otherName(root, dir, name string) string {
	var here os.FileInfo
	for _, other := range slices.Sorted(maps.Keys(g.in[dir])) {
		if !strings.EqualFold(name, other) && (isASCII(name) || isASCII(other)) {
			continue
		}
		if here == nil {
			var err error
			if here, err = os.Lstat(filepath.Join(root, dir, name)); err != nil {
				return ""
			}
		}
		if fi, err := os.Lstat(filepath.Join(root, dir, other)); err == nil && os.SameFile(here, fi) {
			return other
		}
	}
	return ""
}

func isASCII(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r >= utf8.RuneSelf })
}
