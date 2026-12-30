// Package pathname compares and resolves the names of files. One file has many names:
// a symbolic link in any directory above it gives it another. Each package that
// compared them on its own missed some of them, or took a directory named "..a" or a
// root directory for something else.
package pathname

import (
	"io/fs"
	"os"
	"path/filepath"
)

// Real returns a path without symbolic links, or the path itself when it leads
// nowhere.
func Real(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

// RealParent returns the path of a file without symbolic links in its directory. A
// link that is the file itself stays.
func RealParent(path string) string {
	if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		return filepath.Join(dir, filepath.Base(path))
	}
	return path
}

// Resolved returns a path without symbolic links, as far as it exists.
func Resolved(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	if dir := filepath.Dir(path); dir != path {
		return filepath.Join(Resolved(dir), filepath.Base(path))
	}
	return path
}

// Below returns the path of a file from dir, which is "." for dir itself, and false
// when it is neither dir nor below it. It goes by the names alone: pass both through
// Real when a symbolic link can be in one of them.
func Below(dir, path string) (rel string, ok bool) {
	rel, err := filepath.Rel(dir, path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	return rel, true
}

// Within reports whether path is dir or below it, as Below does.
func Within(dir, path string) bool {
	_, ok := Below(dir, path)
	return ok
}

// In returns the path that a name has from dir. An absolute one stays.
func In(dir, name string) string {
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(dir, name)
}

// Same reports whether both names are of one file or directory that is there.
func Same(a, b string) bool {
	x, err := os.Stat(a)
	return err == nil && Is(b, x)
}

// Is reports whether a name is of the file that os.Stat described.
func Is(name string, info fs.FileInfo) bool {
	fi, err := os.Stat(name)
	return err == nil && os.SameFile(fi, info)
}

// IsLink reports whether a path is a symbolic link.
func IsLink(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode()&fs.ModeSymlink != 0
}
