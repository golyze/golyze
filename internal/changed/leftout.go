package changed

import (
	"errors"
	"io/fs"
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
	// unknown says why git did not tell them, which is not the same as none.
	unknown error
}

// LeftOutOf finds those of the repository that dir is in. Without one there are none.
func LeftOutOf(dir string) *LeftOut {
	repo, err := open(dir, "%v", "%v")
	switch {
	case err == nil:
		return repo.LeftOut()
	case hasRepository(dir):
		return &LeftOut{unknown: err}
	}
	return &LeftOut{}
}

// hasRepository reports whether dir looks like a part of a repository, for when git does
// not say: it is not installed, or refuses one that belongs to another user.
func hasRepository(dir string) bool {
	if os.Getenv("GIT_DIR") != "" {
		return true
	}
	for {
		// git passes over a directory without HEAD. In a linked working tree .git is a
		// file, for which the error is another one.
		if _, err := os.Lstat(filepath.Join(dir, ".git", "HEAD")); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// LeftOut finds them.
func (r *Repo) LeftOut() *LeftOut {
	l := &LeftOut{repo: r, dirs: map[string][]string{}, read: map[string][]baseline.SourceFile{}}
	out, err := r.git(call{}, "ls-files", "-t", "-z")
	if err != nil {
		l.unknown = err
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

// Absent reports whether the file of an entry is such a file, or can be one as git does
// not tell.
func (f *LeftOutFiles) Absent(module string, e baseline.Entry) bool {
	if e.Older() {
		return false
	}
	if _, err := os.Lstat(e.PathIn(module)); err == nil {
		return false
	}
	l, known := f.of[module]
	if !known {
		if repo, err := OpenForBase(module); err != nil {
			l = LeftOutOf(module)
		} else {
			if f.by[repo.Root] == nil {
				f.stampIndex(repo)
				f.by[repo.Root] = repo.LeftOut()
			}
			l = f.by[repo.Root]
		}
		f.of[module] = l
	}
	if l.unknown != nil {
		return true
	}
	dir, ok := l.dirOf(module, e)
	return ok && slices.ContainsFunc(l.dirs[dir], func(name string) bool { return baseline.FileName(name) == e.FileName() })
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
// baseline of a module, or can have it. The error is that git does not tell whether the
// file of the entry, which is not there, is one of them.
func (l *LeftOut) Has(module string, e baseline.Entry) (bool, error) {
	if l.unknown != nil {
		if _, err := os.Lstat(e.PathIn(module)); err == nil || e.Older() {
			return false, nil
		}
		return false, l.unknown
	}
	dir, ok := l.dirOf(module, e)
	if !ok {
		return false, nil
	}
	var names []string
	for _, name := range l.dirs[dir] {
		if e.Decl == baseline.OfFile(name) {
			return true, nil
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
			return len(names) > 0, nil
		}
		for i, name := range names {
			files = append(files, baseline.ParseSource(l.repo.path(name), append([]byte{}, contents[i]...)))
		}
		l.read[dir] = files
	}
	for _, f := range files {
		if f.CanHave(e) {
			return true, nil
		}
	}
	return false, nil
}
