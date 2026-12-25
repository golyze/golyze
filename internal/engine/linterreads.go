package engine

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
)

// linterReads are the files that the checks of a run read by themselves (see
// linters.Check.Reads), as they are at the first look at them.
type linterReads struct {
	s      *scope
	checks []*linters.Check
	mu     sync.Mutex
	files  map[linters.Read]*linterFile
}

type linterFile struct {
	once sync.Once
	// ok: it could be read, or for a Presence, something is there.
	ok bool
	st fileStamp // for a Glob, only the hash of what matches
	// dirs are those that a Glob looks in.
	dirs []dirStamp
}

func newLinterReads(s *scope) *linterReads {
	r := &linterReads{s: s, files: map[linters.Read]*linterFile{}}
	for _, chk := range s.checks {
		if chk.Reads != nil {
			r.checks = append(r.checks, chk)
		}
	}
	// The configurations that apply decide the order of s.checks.
	slices.SortFunc(r.checks, func(a, b *linters.Check) int { return cmp.Compare(a.ID(), b.ID()) })
	return r
}

// key adds to the key of a root what its checks read. The paths count too,
// also of files that do not exist: they can depend on the directory of the run.
func (r *linterReads) key(p *load.Package, root cache.Key) cache.Key {
	c := r.s.files[p]
	var reads []linters.Read
	for _, chk := range r.checks {
		if !r.s.on(c, chk) {
			continue
		}
		entries, _ := ruleEntries(c, chk.ID())
		for _, e := range entries {
			for _, read := range chk.Reads(p.Dir, resolvePaths(chk, e.Options, filepath.Dir(e.Source))) {
				if abs, err := filepath.Abs(read.Path); err == nil {
					read.Path = abs
				}
				if !slices.Contains(reads, read) {
					reads = append(reads, read)
				}
			}
		}
	}
	if len(reads) == 0 {
		return root
	}
	h := cache.NewHasher("reads").Key(root)
	for _, read := range reads {
		f := r.look(read)
		h.String(read.Path).Int(boolInt(read.Presence)).Int(boolInt(read.Glob)).Int(boolInt(f.ok)).Key(f.st.Hash)
	}
	return h.Sum()
}

func (r *linterReads) look(read linters.Read) *linterFile {
	r.mu.Lock()
	f := r.files[read]
	if f == nil {
		f = &linterFile{}
		r.files[read] = f
	}
	r.mu.Unlock()
	f.once.Do(func() {
		switch {
		case read.Glob:
			f.st.Hash, f.dirs = r.glob(read.Path)
			return
		case read.Presence:
			_, err := os.Lstat(read.Path)
			f.ok = err == nil
			return
		}
		fi, err := os.Stat(read.Path)
		if err != nil {
			return
		}
		if b, err := os.ReadFile(read.Path); err == nil {
			f.st, f.ok = stampOf(read.Path, fi, b), true
		}
	})
	return f
}

// glob hashes the files that match a pattern, each of which it looks at, and
// stamps the directories where another one can appear.
func (r *linterReads) glob(pattern string) (cache.Key, []dirStamp) {
	var dirs []dirStamp
	// Before the files are listed: one created later changes a stamp.
	for dir := filepath.Dir(pattern); ; dir = filepath.Dir(dir) {
		literal := !strings.ContainsAny(dir, `*?[\`)
		found := []string{dir}
		if !literal {
			found, _ = filepath.Glob(dir)
		}
		for _, d := range found {
			if fi, err := os.Stat(d); err != nil {
				r.look(linters.Read{Path: d}) // stamp notes what is missing
			} else if fi.IsDir() {
				dirs = append(dirs, newDirStamp(d, fi))
			}
		}
		if literal || dir == filepath.Dir(dir) {
			break
		}
	}
	files, _ := filepath.Glob(pattern) // the linter tells of a bad pattern
	h := cache.NewHasher("glob")
	for _, path := range files {
		f := r.look(linters.Read{Path: path})
		h.String(path).Int(boolInt(f.ok)).Key(f.st.Hash)
	}
	return h.Sum(), dirs
}

// stamp notes the files in the manifest, apart from what the listing depends
// on. The stamp of a directory shows a file that is created or deleted there.
func (r *linterReads) stamp(m *manifest, dirs stampedDirs) {
	stamped := map[string]bool{}
	parent := func(path string) {
		dir := filepath.Dir(path)
		if path != filepath.Clean(path) {
			dir, _ = filepath.Split(path)
		}
		if dirs.seen[dir] || stamped[dir] {
			return
		}
		stamped[dir] = true
		if fi, err := os.Stat(dir); err == nil {
			m.RecordDirs = append(m.RecordDirs, newDirStamp(dir, fi))
		}
	}
	// A link is followed by hand: its directory does not show that a file
	// appears where it leads. What it names is not cleaned: the system takes a
	// ".." from where the links before it lead, not from the path as written.
	missing := func(path string) {
		for range 40 { // it can lead to itself
			to, err := os.Readlink(path)
			if err != nil {
				break
			}
			parent(path)
			if !filepath.IsAbs(to) {
				dir, _ := filepath.Split(path)
				to = dir + to
			}
			path = to
		}
		fi, err := os.Stat(path)
		switch {
		case err == nil && fi.IsDir():
			parent(path)
		// shows cleans the path, so it cannot tell of one that is not clean.
		case errors.Is(err, fs.ErrNotExist) && path == filepath.Clean(path) && dirs.shows(path):
		default: // for one that cannot be read, the stamp never holds
			m.RecordFiles = append(m.RecordFiles, fileStamp{Path: path, Size: noFile})
		}
	}
	for read, f := range r.files {
		switch {
		case read.Glob: // the files that match are in r.files
			m.RecordDirs = append(m.RecordDirs, f.dirs...)
		case read.Presence:
			parent(read.Path)
		case f.ok:
			m.RecordFiles = append(m.RecordFiles, f.st)
		default:
			missing(read.Path)
		}
	}
}
