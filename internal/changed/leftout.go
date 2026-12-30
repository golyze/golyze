package changed

import (
	"os"
	"path"
	"path/filepath"
	"slices"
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

// LeftOutFiles tells of the entries in the baselines of modules whose file git tracks and
// leaves out of the working tree. It does not look into the file, unlike LeftOut.Has: a
// partial clone would have to fetch it. It asks git only for a file that is not there.
type LeftOutFiles struct {
	of, by  map[string]*LeftOut // by module, and by repository
	indexes []baseline.File
}

// NewLeftOutFiles returns one that has not asked git yet.
func NewLeftOutFiles() *LeftOutFiles {
	return &LeftOutFiles{of: map[string]*LeftOut{}, by: map[string]*LeftOut{}}
}

// Absent reports whether the file of an entry is such a file.
func (f *LeftOutFiles) Absent(module string, e baseline.Entry) bool {
	if e.Older() {
		return false
	}
	if _, err := os.Lstat(filepath.Join(module, filepath.FromSlash(e.Dir), e.FileName())); err == nil {
		return false
	}
	l, known := f.of[module]
	if !known {
		if repo, err := OpenForBase(module); err == nil {
			if f.by[repo.Root] == nil {
				f.stampIndex(repo)
				f.by[repo.Root] = repo.LeftOut()
			}
			l = f.by[repo.Root]
		}
		f.of[module] = l
	}
	if l == nil {
		return false
	}
	dir, ok := l.dirOf(module, e)
	return ok && slices.Contains(l.dirs[dir], path.Join(dir, e.FileName()))
}

// Read returns the index files that git has answered from, as they were before.
func (f *LeftOutFiles) Read() []baseline.File { return f.indexes }

func (f *LeftOutFiles) stampIndex(repo *Repo) {
	name, err := repo.gitPath("index")
	if err != nil {
		return
	}
	index := baseline.File{Path: name}
	if info, err := os.Stat(name); err == nil {
		index.Info = info
		index.Data, _ = os.ReadFile(name)
	}
	f.indexes = append(f.indexes, index)
}

// dirOf returns the directory of an entry in the repository.
func (l *LeftOut) dirOf(module string, e baseline.Entry) (string, bool) {
	if len(l.dirs) == 0 {
		return "", false
	}
	// Rel resolves the links above a name, and the entry's directory can be gone.
	top, ok := l.repo.Rel(filepath.Join(module, "go.mod"))
	return path.Join(path.Dir(top), e.Dir), ok
}

// Has reports whether one of the files has the declaration of an entry in the
// baseline of a module, or can have it.
func (l *LeftOut) Has(module string, e baseline.Entry) bool {
	dir, ok := l.dirOf(module, e)
	if !ok {
		return false
	}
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
		if f.CanHave(e) {
			return true
		}
	}
	return false
}
