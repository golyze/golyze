package changed

import (
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
)

// LeftOut are the files that git tracks and leaves out of the working tree, as in a
// sparse checkout.
type LeftOut struct {
	repo *Repo
	dirs map[string][]string // the names of the files, by their directory
	read map[string][]baseline.SourceFile
}

// LeftOut finds them. Without git's answer there are none.
func (r *Repo) LeftOut() *LeftOut {
	l := &LeftOut{repo: r, dirs: map[string][]string{}, read: map[string][]baseline.SourceFile{}}
	out, err := r.git(call{}, "ls-files", "-t", "-z")
	if err != nil {
		return l
	}
	for entry := range strings.SplitSeq(string(out), "\x00") {
		name, ok := strings.CutPrefix(entry, "S ")
		if !ok {
			continue
		}
		// Of a sparse checkout, a file can be there all the same.
		if _, err := os.Lstat(r.path(name)); err != nil {
			l.dirs[path.Dir(name)] = append(l.dirs[path.Dir(name)], name)
		}
	}
	return l
}

// Has reports whether one of the files has the declaration of an entry in the
// baseline of a module, or can have it.
func (l *LeftOut) Has(module string, e baseline.Entry) bool {
	if len(l.dirs) == 0 {
		return false
	}
	// Rel resolves the links above a name, and the entry's directory can be gone.
	top, ok := l.repo.Rel(filepath.Join(module, "go.mod"))
	if !ok {
		return false
	}
	dir := path.Join(path.Dir(top), e.Dir)
	var names []string
	for _, name := range l.dirs[dir] {
		if strings.TrimPrefix(e.Decl, baseline.FileMark) == path.Base(name) {
			return true
		}
		if path.Ext(name) == ".go" {
			names = append(names, name)
		}
	}
	files, known := l.read[dir]
	if !known {
		// The index has them, whatever commit is compared with.
		contents, err := l.repo.contents(Reference{}, names)
		if err != nil {
			return len(names) > 0
		}
		for i, name := range names {
			files = append(files, baseline.ParseSource(l.repo.path(name), append([]byte{}, contents[i]...)))
		}
		l.read[dir] = files
	}
	for _, f := range files {
		if f.Broken || f.Has(e) {
			return true
		}
	}
	return false
}
