package engine

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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
	st fileStamp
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
		h.String(read.Path).Int(boolInt(read.Presence)).Int(boolInt(f.ok)).Key(f.st.Hash)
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
		if read.Presence {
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

// stamp notes the files in the manifest, apart from what the listing depends
// on. The stamp of a directory shows a file that is created or deleted there.
func (r *linterReads) stamp(m *manifest, dirs stampedDirs) {
	stamped := map[string]bool{}
	parent := func(path string) {
		dir := filepath.Dir(path)
		if dirs.seen[dir] || stamped[dir] {
			return
		}
		stamped[dir] = true
		if fi, err := os.Stat(dir); err == nil {
			m.RecordDirs = append(m.RecordDirs, dirStamp{dir, fi.ModTime().UnixNano()})
		}
	}
	// A link is followed by hand: its directory does not show that a file
	// appears where it leads.
	missing := func(path string) {
		for range 40 { // it can lead to itself
			to, err := os.Readlink(path)
			if err != nil {
				break
			}
			parent(path)
			if !filepath.IsAbs(to) {
				to = filepath.Join(filepath.Dir(path), to)
			}
			path = to
		}
		fi, err := os.Stat(path)
		switch {
		case err == nil && fi.IsDir():
			parent(path)
		case errors.Is(err, fs.ErrNotExist) && dirs.shows(path):
		default: // for one that cannot be read, the stamp never holds
			m.RecordFiles = append(m.RecordFiles, fileStamp{Path: path, Size: -1})
		}
	}
	for read, f := range r.files {
		switch {
		case read.Presence:
			parent(read.Path)
		case f.ok:
			m.RecordFiles = append(m.RecordFiles, f.st)
		default:
			missing(read.Path)
		}
	}
}
