package cache

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// Others returns those of the entries of dir that golyze did not store, by the names
// that Trim goes by. It reports false when dir is neither the cache dir nor the
// directory of a kind in it. The directories of kinds are among the others, since
// something else can be in them.
func Others(cacheDir, dir string, entries []fs.DirEntry) ([]fs.DirEntry, bool) {
	var stored func(e fs.DirEntry) bool
	if dir == cacheDir {
		stored = func(e fs.DirEntry) bool { return e.Name() == trimFile }
	} else if filepath.Dir(dir) == cacheDir {
		stored = storedIn(filepath.Base(dir))
	}
	if stored == nil {
		return nil, false
	}
	return slices.DeleteFunc(slices.Clone(entries), stored), true
}

// storedIn returns what tells the entries in the directory of a kind, or nil for
// another directory.
func storedIn(name string) func(e fs.DirEntry) bool {
	if slices.ContainsFunc(kinds, func(k Kind) bool { return k.name == name }) {
		return func(e fs.DirEntry) bool { return e.IsDir() && isHex(e.Name(), 2) }
	}
	i := slices.IndexFunc(dirKinds, func(k DirKind) bool { return k.name == name })
	if i < 0 {
		return nil
	}
	return func(e fs.DirEntry) bool {
		if !e.IsDir() {
			return e.Name() == lockFile
		}
		return isHex(e.Name(), dirKinds[i].digits) || isTemp(e.Name(), tmpName) || isTemp(e.Name(), goneName)
	}
}

// OthersKey identifies the names and types of what is in the cache dir, and in the
// directories of the kinds, that golyze did not store there.
func OthersKey(cacheDir string) Key {
	h := NewHasher("others")
	var add func(dir string)
	add = func(dir string) {
		entries, _ := os.ReadDir(dir)
		others, _ := Others(cacheDir, dir, entries)
		for _, e := range others {
			path := filepath.Join(dir, e.Name())
			if dir == cacheDir && e.IsDir() && storedIn(e.Name()) != nil {
				add(path) // golyze can have made the directory
				continue
			}
			h.String(path).Int(int64(e.Type()))
		}
	}
	add(cacheDir)
	return h.Sum()
}
