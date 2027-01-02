package cache

import (
	"errors"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// maxAge is how long an entry stays that no run uses.
	maxAge = 5 * 24 * time.Hour
	// markInterval is how far the modification time of an entry can lie behind
	// its last use: marking every entry at every use would slow runs down.
	markInterval = time.Hour
	trimInterval = 24 * time.Hour

	// trimFile names the part of the cache where Trim goes on. It is empty when
	// Trim has reached the end, which was at its modification time.
	trimFile = "golyze-trim.txt"
	tmpName  = ".tmp-"
	goneName = ".gone-" // the directory of an entry that is being removed

	lockFile = "lock" // in the directory of a DirKind, and in an entry that HoldDir holds
	// lockWait is far longer than a golyze that works holds a lock.
	lockWait = 5 * time.Second
)

var (
	errBusy = errors.New("locked by another process")
	errLate = errors.New("out of time")
)

// Trim removes from the cache dir what no run has used for maxAge. It goes
// over the cache once in trimInterval, for about as long as budget in each
// call until it has reached the end. What does not have the name of an entry
// is not golyze's and stays.
func Trim(dir string, budget time.Duration) {
	now := time.Now()
	state := filepath.Join(dir, trimFile)
	var next string
	if fi, err := os.Lstat(state); err == nil {
		if !fi.Mode().IsRegular() {
			return // not golyze's
		}
		if since := now.Sub(fi.ModTime()); fi.Size() == 0 && since < trimInterval && since > -markInterval {
			return
		}
		b, _ := os.ReadFile(state)
		next = string(b)
	}
	parts := trimParts(dir)
	i, _ := slices.BinarySearch(parts, next)
	parts = parts[i:]
	goOnAt := func() bool {
		var next string
		if len(parts) > 0 {
			next = parts[0]
		}
		// Not written in place, where a link leads to a file of the user.
		_ = os.Remove(state)
		f, err := os.OpenFile(state, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return false
		}
		_, err = f.WriteString(next)
		return errors.Join(err, f.Close()) == nil
	}
	// Written first too: where that fails, nothing can be removed either, and
	// each run would look for it again. Or another run is at it.
	if !goOnAt() {
		return
	}
	t := trimmer{before: now.Add(-maxAge - markInterval), deadline: now.Add(budget)}
	for len(parts) > 0 && t.trim(dir, parts[0]) {
		parts = parts[1:]
		if t.late() {
			break
		}
	}
	goOnAt()
}

// trimParts lists what Trim looks at in one piece, sorted: each directory of
// a Kind and each DirKind. golyze makes no symbolic links, so what is behind
// one can belong to something else.
func trimParts(dir string) []string {
	var parts []string
	for _, k := range kinds {
		if !isDir(filepath.Join(dir, k.name)) {
			continue
		}
		shards, _ := os.ReadDir(filepath.Join(dir, k.name))
		for _, s := range shards {
			if s.IsDir() && isHex(s.Name(), 2) {
				parts = append(parts, k.name+"/"+s.Name())
			}
		}
	}
	for _, k := range dirKinds {
		if isDir(k.In(dir)) {
			parts = append(parts, k.name)
		}
	}
	slices.Sort(parts)
	return parts
}

type trimmer struct {
	before   time.Time // entries last used before it are removed
	deadline time.Time
}

func (t trimmer) late() bool { return time.Now().After(t.deadline) }

// trim removes the old entries of one part. It returns false when that is not
// finished: at the deadline, after at least one, or as another run has the lock.
func (t trimmer) trim(dir, part string) bool {
	if kind, shard, ok := strings.Cut(part, "/"); ok {
		return t.trimFiles(filepath.Join(dir, kind, shard), shard)
	}
	k := dirKinds[slices.IndexFunc(dirKinds, func(k DirKind) bool { return k.name == part })]
	root := k.In(dir)
	in, err := os.OpenRoot(root)
	if err != nil {
		return true
	}
	defer func() { _ = in.Close() }()
	for _, name := range goneIn(root) {
		if _, inTime := t.remove(in, name); !inTime {
			return false
		}
	}
	gone, err := k.retire(root, 0, t.deadline, func(entries []dirEntry) []dirEntry {
		return slices.DeleteFunc(entries, func(e dirEntry) bool { return !e.used.Before(t.before) })
	})
	for _, name := range gone {
		if t.late() {
			return false
		}
		if _, inTime := t.remove(in, name); !inTime {
			return false
		}
	}
	return !errors.Is(err, errBusy) && !errors.Is(err, errLate)
}

// remove deletes a directory, a copy of a repository perhaps, which takes far
// longer than a run may. It stops at the deadline, after at least one file; what
// it cannot delete is not worth another call. It does not follow symbolic
// links, which such a copy has.
func (t trimmer) remove(parent *os.Root, name string) (gone, inTime bool) {
	if dir, err := parent.OpenRoot(name); err == nil {
		inTime := t.empty(dir)
		_ = dir.Close()
		if !inTime {
			return false, false
		}
	}
	gone = parent.Remove(name) == nil
	return gone, !gone || !t.late()
}

// empty is remove for what is in the directory.
func (t trimmer) empty(dir *os.Root) bool {
	const ignore = ".gitignore"
	for {
		f, err := dir.Open(".")
		if err != nil {
			return true
		}
		removed, ignores, left := false, false, false
		for err == nil {
			// To read a large directory to its end can take longer than a run may.
			var entries []os.DirEntry
			entries, err = f.ReadDir(100)
			for _, e := range entries {
				if e.Name() == ignore && !e.IsDir() {
					ignores = true
					continue
				}
				var gone, inTime bool
				if e.IsDir() {
					gone, inTime = t.remove(dir, e.Name())
				} else {
					gone = dir.Remove(e.Name()) == nil
					inTime = !gone || !t.late()
				}
				if !inTime {
					_ = f.Close()
					return false
				}
				removed, left = removed || gone, left || !gone
			}
		}
		_ = f.Close()
		// A directory that changes while it is read can hide entries.
		if removed {
			continue
		}
		// In a cache that is in a repository, it hides from git what is left,
		// such as what golyze may not remove.
		if ignores && !left && errors.Is(err, io.EOF) {
			_ = dir.Remove(ignore)
		}
		return true
	}
}

func (t trimmer) trimFiles(dir, shard string) bool {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		name := e.Name()
		entry := isHex(name, 64) && name[:2] == shard
		if !entry && !isTemp(name, tmpName) || !e.Type().IsRegular() || !t.old(e) {
			continue
		}
		if os.Remove(filepath.Join(dir, name)) == nil && t.late() {
			return false
		}
	}
	return true
}

func (t trimmer) old(e os.DirEntry) bool {
	fi, err := e.Info()
	return err == nil && fi.ModTime().Before(t.before)
}

// MkdirTemp makes a directory to prepare an entry in, which is then renamed into
// place in root. Trim knows its name, should the run be killed before.
func MkdirTemp(root string) (string, error) {
	return os.MkdirTemp(root, tmpName) //golyze:ignore local/tempdir Trim removes it
}

// TempName returns a name as MkdirTemp gives it, for an entry that no other run is to
// find: KeepLast and Trim remove it once nothing holds it.
func TempName() string { return tmpName + strconv.FormatUint(rand.Uint64(), 10) }

// MkdirHeld is MkdirTemp for a kind that KeepLast is called for, which removes the
// directory once held is closed. held is nil where files cannot be locked.
func MkdirHeld(root string) (dir string, held *os.File, err error) {
	if kind, err := lock(filepath.Join(root, lockFile), false, lockWait); err == nil {
		defer func() { _ = kind.Close() }()
	}
	if dir, err = MkdirTemp(root); err == nil {
		held, _ = lock(filepath.Join(dir, lockFile), false, 0)
	}
	return dir, held, err
}

// UseDir reports whether the entry dir of a DirKind is there, and marks it as
// used. An entry is there once it holds the file done. Trim then leaves it
// alone for maxAge, but KeepLast does not.
func UseDir(dir, done string) bool {
	return useDir(dir, done, func() {})
}

// HoldDir is UseDir and also keeps the entry until held is closed. held is nil
// where files cannot be locked, and nothing keeps the entry then.
func HoldDir(dir, done string) (held *os.File, ok bool) {
	ok = useDir(dir, done, func() { held, _ = lock(filepath.Join(dir, lockFile), false, lockWait) })
	return held, ok
}

// MakeDir makes the entry dir of a DirKind, for the user alone, unless it is
// there, and marks it as used: Trim then leaves it alone for maxAge, and after
// that as long as another process has its file "lock" locked.
func MakeDir(dir string) error {
	root := filepath.Dir(dir)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	if kind, err := lock(filepath.Join(root, lockFile), false, lockWait); err == nil {
		defer func() { _ = kind.Close() }()
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	now := time.Now()
	return os.Chtimes(dir, now, now)
}

// useDir calls found when the entry is there, while none can be removed.
func useDir(dir, done string, found func()) bool {
	if kind, err := lock(filepath.Join(filepath.Dir(dir), lockFile), false, lockWait); err == nil {
		defer func() { _ = kind.Close() }()
	}
	if _, err := os.Stat(filepath.Join(dir, done)); err != nil {
		return false
	}
	found()
	// Not the time of a file in it: golyze takes the modification time of its
	// own executable for the version of the build.
	now := time.Now()
	_ = os.Chtimes(dir, now, now)
	return true
}

// KeepLast removes the entries of the kind in the cache dir except the one
// called name and the others used last, n in all, and what killed runs left.
// Their users have to cope with that: HoldDir prevents it, UseDir does not.
func (k DirKind) KeepLast(dir, name string, n int) {
	root := k.In(dir)
	_, _ = k.retire(root, lockWait, time.Time{}, func(entries []dirEntry) []dirEntry {
		var left, stored []dirEntry
		for _, e := range entries {
			if isTemp(e.name, tmpName) {
				left = append(left, e)
			} else if e.name != name {
				stored = append(stored, e)
			}
		}
		slices.SortFunc(stored, func(a, b dirEntry) int { return b.used.Compare(a.used) })
		return append(left, stored[min(n-1, len(stored)):]...)
	})
	for _, name := range goneIn(root) {
		_ = os.RemoveAll(filepath.Join(root, name))
	}
}

type dirEntry struct {
	name string
	used time.Time
}

// retire renames the entries that pick returns, unless one is held, and returns
// their new names. The directories of MkdirTemp are entries too. Deleted in
// place, an entry would lose its files one by one while a run that has found it
// reads them. With a deadline it stops there, after at least one, and returns
// errLate.
func (k DirKind) retire(root string, wait time.Duration, deadline time.Time, pick func([]dirEntry) []dirEntry) ([]string, error) {
	if !isDir(root) {
		return nil, nil // see trimParts
	}
	held, err := lock(filepath.Join(root, lockFile), true, wait)
	locks := err == nil
	if locks {
		defer func() { _ = held.Close() }()
	} else if k != Worker || errors.Is(err, errBusy) || errors.Is(err, fs.ErrPermission) {
		// Where files cannot be locked, binaries are removed all the same: they
		// take the most space, and one that is gone is built again.
		return nil, err
	}
	dirs, _ := os.ReadDir(root)
	var entries []dirEntry
	for _, d := range dirs {
		temp := isTemp(d.Name(), tmpName)
		if !d.IsDir() || !temp && !isHex(d.Name(), k.digits) {
			continue
		}
		fi, err := d.Info()
		if err != nil || temp && !locks && time.Since(fi.ModTime()) < maxAge {
			continue // perhaps another run is at it
		}
		entries = append(entries, dirEntry{d.Name(), fi.ModTime()})
	}
	var gone []string
	for _, e := range pick(entries) {
		if len(gone) > 0 && !deadline.IsZero() && time.Now().After(deadline) {
			return gone, errLate
		}
		dir := filepath.Join(root, e.name)
		if isHeld(dir, locks) {
			continue
		}
		if name := newGoneName(); os.Rename(dir, filepath.Join(root, name)) == nil {
			gone = append(gone, name)
		}
	}
	return gone, nil
}

// Replace renames tmp to dir, an entry of a DirKind that is there and no longer
// holds. A run that reads the old one keeps its files until Trim removes them.
func Replace(tmp, dir string) error {
	if err := os.Rename(dir, filepath.Join(filepath.Dir(dir), newGoneName())); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Rename(tmp, dir)
}

func newGoneName() string { return goneName + strconv.FormatUint(rand.Uint64(), 10) }

// isHeld is also true when it cannot tell, as with the lock of another user,
// although files can be locked here.
func isHeld(dir string, locks bool) bool {
	name := filepath.Join(dir, lockFile)
	if _, err := os.Lstat(name); errors.Is(err, fs.ErrNotExist) {
		return false
	}
	held, err := lock(name, true, 0)
	_ = held.Close()
	return err != nil && (locks || errors.Is(err, errBusy))
}

// goneIn lists what calls of retire did not get to delete.
func goneIn(root string) (names []string) {
	if !isDir(root) {
		return nil // see trimParts
	}
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if e.IsDir() && isTemp(e.Name(), goneName) {
			names = append(names, e.Name())
		}
	}
	return names
}

// isDir is false for a symbolic link.
func isDir(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.IsDir()
}

func isHex(s string, n int) bool {
	return len(s) == n && strings.Trim(s, "0123456789abcdef") == ""
}

// isTemp recognizes what os.CreateTemp, os.MkdirTemp and newGoneName make of prefix.
func isTemp(name, prefix string) bool {
	digits, ok := strings.CutPrefix(name, prefix)
	return ok && digits != "" && strings.Trim(digits, "0123456789") == ""
}
