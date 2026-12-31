package engine

import (
	"bytes"
	"encoding/gob"
	"io/fs"
	"os"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
)

// manifest is what a no-change rerun compares and returns: every file and
// directory the previous run depended on, and its result.
type manifest struct {
	Written int64
	// Listing is the cache key of the go list output the run used.
	Listing cache.Key
	// Headers is the cache key of the listing texts of the files, or zero
	// when no file has one. Kept apart from Files, which a run with
	// no change decodes: a field more in each stamp cost such runs 2 to 4%.
	Headers cache.Key
	headers []headerStamp
	// DirNames is the cache key of the names in each directory of Dirs,
	// apart from Dirs for the same reason as Headers.
	DirNames cache.Key
	dirNames []nameStamp
	// Fixes is the cache key of the fixes of Issues, or zero when none has one,
	// apart from Issues for the same reason. Only a run that shows them reads it.
	Fixes cache.Key
	// Kept is that of the Result, and Errors has the texts of its errors.
	Kept
	Errors []string
	Files  []fileStamp
	Dirs   []dirStamp
	// CacheDir is set when the cache is in a directory that Dirs would have. Its
	// names are those of cache.OthersKey: golyze itself changes the modification time.
	CacheDir nameStamp
	// Tests is that of the build of the run: with Tags and Configs, what the
	// next run of edited files need not find again.
	Tests bool
	// What the baselines were read from is apart from Files and Dirs, since the
	// listing stays valid when it changes.
	RecordFiles []fileStamp
	RecordDirs  []dirStamp
	// CgoFailed: cgo failed on a package of the run, or only the go command can
	// ask pkg-config for its flags. It can work for the next one, or differ,
	// without a change of what the manifest lists, so that run lints again.
	CgoFailed bool
	// CHeaders are what the C compiler read for the packages that use cgo,
	// which no stamp of Files or Dirs covers.
	CHeaders  []load.Header
	PkgConfig []load.PkgConfig
	// Programs are not in Files: another one can come to a name in PATH.
	Programs programs
	// samePrograms reports whether they hold, and looks once.
	samePrograms func() bool
	// Views are those of the scope.
	Views []config.View
	// SkippedUnread: the run passed over a file or a target that another one,
	// with the same key, may fail for.
	SkippedUnread bool
}

type dirStamp struct {
	Path  string
	MTime int64
	// Mode is what modeOf makes of a directory's permissions.
	Mode uint32
}

func newDirStamp(path string, fi fs.FileInfo) dirStamp {
	return dirStamp{path, fi.ModTime().UnixNano(), modeOf(fi, 0o755)}
}

// modeOf is the permissions of a file, which decide whether go can read it and
// change without its modification time. Against the usual ones it is zero,
// which gob leaves out: a field more in each stamp cost a run with no change.
func modeOf(fi fs.FileInfo, usual fs.FileMode) uint32 {
	return uint32(fi.Mode().Perm() ^ usual)
}

func readManifest(store *cache.Store, k cache.Key) *manifest {
	b, ok := store.Get(cache.Run, k)
	if !ok {
		return nil
	}
	var m manifest
	if gob.NewDecoder(bytes.NewReader(b)).Decode(&m) != nil {
		return nil
	}
	m.samePrograms = sync.OnceValue(m.Programs.hold)
	return &m
}

// unchanged reports whether every file and directory the run depended on
// is as it was, as far as the manifest can tell.
func (m *manifest) unchanged() bool {
	if m.CgoFailed {
		return false
	}
	// Beside the stamps, since each answer takes a process.
	pkgConfig := make(chan bool, 1)
	go func() { pkgConfig <- load.SamePkgConfig(m.PkgConfig) }()
	go m.samePrograms()
	return m.sameCacheDir() && m.unchangedAmong(m.Files, m.Dirs) && m.unchangedAmong(m.RecordFiles, m.RecordDirs) &&
		!slices.ContainsFunc(m.Views, func(v config.View) bool { return !v.Holds() }) && load.SameHeaders(m.CHeaders) && m.samePrograms() && <-pkgConfig
}

func (m *manifest) sameCacheDir() bool {
	return m.CacheDir.Path == "" || cache.OthersKey(m.CacheDir.Path) == m.CacheDir.Names
}

func (m *manifest) unchangedAmong(files []fileStamp, dirs []dirStamp) bool {
	for _, st := range files {
		fi, err := os.Stat(st.Path)
		if err != nil {
			if st.holdsWithout(err) {
				continue
			}
			return false
		}
		if !st.holds(fi) {
			return false
		}
		if st.MTime >= m.Written-mtimeSlack {
			b, err := os.ReadFile(st.Path)
			if err != nil || contentHash(b) != st.Hash {
				return false
			}
		}
	}
	for _, d := range dirs {
		fi, err := os.Stat(d.Path)
		if err != nil || fi.ModTime().UnixNano() != d.MTime || modeOf(fi, 0o755) != d.Mode {
			return false
		}
	}
	return true
}

// dependedOn lists the files a run depends on: the sources of packages
// outside the module cache and the standard library, and the module and
// workspace files and configuration, of which some may not exist.
func dependedOn(in *listingInputs, s *scope) (sources, others []string) {
	g := in.g
	modcache := g.ModCache()
	for _, p := range g.Packages {
		// The source of a test main is not looked at. The go command writes it to its
		// build cache from the test files, during this very run if it is not there.
		if modcache.Immutable(p) || p.IsTestMain() {
			continue
		}
		// go lists none or part of the files of a package that it cannot read.
		// Recorded as missing, what it may not open is looked at again.
		if p.Dir != "" && len(p.Errors) > 0 {
			for _, u := range load.Unread(g, in.tags, p.Dir) {
				if u.Denied() {
					others = append(others, u.Path)
				}
			}
		}
		for _, l := range [][]string{p.Sources, p.OtherFiles, p.Ignored, p.Embed} {
			sources = append(sources, l...)
		}
	}
	for _, c := range s.configs {
		others = append(others, c.Files...)
	}
	others = slices.Concat(others, in.Files, s.comparedFiles, s.aside.configs, s.aside.files, s.premiseFiles)
	slices.Sort(others)
	others = slices.Compact(others)
	return sources, others
}

// record fills the manifest with what the run depended on and the
// directories stampDirs found.
func (m *manifest) record(in *listingInputs, ft *files, s *scope, dirs stampedDirs) {
	sources, others := dependedOn(in, s)
	notRead := map[string]bool{}
	for _, name := range slices.Concat(sources, dirs.invalid) {
		if _, ok := ft.hash(name); !ok {
			notRead[name] = true
		}
	}
	absent := map[string]bool{}
	for _, name := range slices.Concat(others, dirs.leftOut, dirs.modules) {
		if _, ok := ft.hash(name); !ok {
			absent[name] = true
		}
	}
	for _, name := range slices.Concat(in.Absent, dirs.absent, s.absent()) {
		absent[name] = true
	}
	m.Dirs, m.CacheDir = dirs.stamps, dirs.cacheDir
	for name := range absent {
		fi, err := os.Lstat(name)
		switch {
		case err != nil && dirs.shows(name):
		case err == nil && fi.IsDir(): // go takes no directory for a go.mod or go.work
			m.Dirs = append(m.Dirs, newDirStamp(name, fi))
		default:
			m.Files = append(m.Files, fileStamp{Path: name, Size: noFile})
		}
	}
	for name := range notRead {
		m.Files = append(m.Files, fileStamp{Path: name, Size: unreadFile})
	}
	m.Files = append(m.Files, ft.stamps()...)
	m.headers = ft.headers()
	sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Path < m.Files[j].Path })
	m.dirNames = dirs.names
	m.Views = s.views()
}

// changedSince names an input that changed after the run began at start, and that the
// run can have read before.
func (m *manifest) changedSince(start time.Time, configs []*config.Config) string {
	// They were read before the run.
	for _, c := range configs {
		if !c.ReadAs() {
			return c.Path
		}
	}
	for _, st := range m.Files {
		if during(st.MTime, start) {
			return st.Path
		}
	}
	for _, d := range m.Dirs {
		if during(d.MTime, start) {
			return d.Path
		}
	}
	return ""
}

// put writes m to the cache under k, and beside it what few runs read. g is written as the
// listing unless it is from the cache.
func (m *manifest) put(store *cache.Store, k cache.Key, g *load.Graph) {
	if m.Listing == (cache.Key{}) {
		if b, err := g.Listing(m.Tests); err == nil {
			k := cache.NewHasher("listing").Bytes(b).Sum()
			if store.Put(cache.Listing, k, b) == nil {
				m.Listing = k
			}
		}
	}
	m.keepFixes(store)
	if len(m.headers) > 0 {
		m.Headers = putApart(store, cache.Headers, "headers", m.headers)
	}
	if len(m.dirNames) > 0 {
		m.DirNames = putApart(store, cache.DirNames, "dirnames", m.dirNames)
	}
	var buf bytes.Buffer
	if gob.NewEncoder(&buf).Encode(m) == nil {
		_ = store.Put(cache.Run, k, buf.Bytes())
	}
}

// putApart stores v under the key of its content, and returns the key, or zero if it
// could not.
func putApart(store *cache.Store, kind cache.Kind, name string, v any) cache.Key {
	var buf bytes.Buffer
	if gob.NewEncoder(&buf).Encode(v) != nil {
		return cache.Key{}
	}
	k := cache.NewHasher(name).Bytes(buf.Bytes()).Sum()
	if store.Put(kind, k, buf.Bytes()) != nil {
		return cache.Key{}
	}
	return k
}
