package load

import (
	"io/fs"
	"path/filepath"
)

// WalkListed is filepath.WalkDir for what a pattern such as ./... that starts in
// start covers of the module in root: fn sees no directory that go leaves out by its
// name, by an ignore directive or as another module, and no file in one.
func WalkListed(root, start string, fn fs.WalkDirFunc) error {
	// As in go, a start that is a symbolic link is walked too, with the separator.
	return walkListed(filepath.Clean(start)+string(filepath.Separator), Ignores(root), func(path string, d fs.DirEntry, err error) error {
		return fn(filepath.Clean(path), d, err)
	})
}

func walkListed(start string, ignored func(dir string) bool, fn fs.WalkDirFunc) error {
	return filepath.WalkDir(start, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && (ignored(path) || path != start && (SkippedDir(d.Name()) || IsModuleRoot(path))) {
			return fs.SkipDir
		}
		return fn(path, d, err)
	})
}
