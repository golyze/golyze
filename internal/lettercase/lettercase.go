// Package lettercase finds how the disk spells a name. A file system that ignores
// letter case, as that of macOS does, finds a file by any spelling, but git, the
// globs of a configuration and the baseline compare names.
package lettercase

import (
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// OnDisk returns an absolute path with each name as its directory lists it, as far
// as the path exists. It resolves no symbolic links.
func OnDisk(path string) string {
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(OnDisk(parent), nameIn(parent, filepath.Base(path)))
}

// Target returns an argument that names files from dir, an absolute path that can
// end in a pattern with "...", as the disk spells it.
func Target(dir, arg string) string {
	base, rest := arg, ""
	if i := strings.Index(arg, "..."); i >= 0 {
		i = strings.LastIndexAny(arg[:i], `/`+string(filepath.Separator)) + 1
		base, rest = arg[:i], arg[i:]
	}
	// The names of base in place, so that all else stays as it was typed.
	var out strings.Builder
	at := dir
	if filepath.IsAbs(base) {
		at = filepath.VolumeName(base) + string(filepath.Separator)
		out.WriteString(at)
		base = base[len(at):]
	}
	for base != "" {
		i := strings.IndexAny(base, `/`+string(filepath.Separator))
		if i < 0 {
			i = len(base)
		}
		name, sep := base[:i], base[i:min(i+1, len(base))]
		if name != "" && name != "." && name != ".." {
			name = nameIn(at, name)
		}
		at = filepath.Join(at, name)
		out.WriteString(name + sep)
		base = base[i+len(sep):]
	}
	return out.String() + rest
}

// Exact reports whether the disk spells the names of a slash-separated path below
// root as it does. A path that does not exist is none.
func Exact(root, path string) bool {
	at := root
	for name := range strings.SplitSeq(path, "/") {
		if name == "" || name == "." {
			continue
		}
		if _, err := os.Lstat(filepath.Join(at, name)); err != nil || nameIn(at, name) != name {
			return false
		}
		at = filepath.Join(at, name)
	}
	return true
}

// nameIn returns the name by which dir lists what it finds as name.
func nameIn(dir, name string) string {
	here, err := os.Lstat(filepath.Join(dir, name))
	if err != nil {
		return name
	}
	same := func(other string) bool {
		fi, err := os.Lstat(filepath.Join(dir, other))
		return err == nil && os.SameFile(here, fi)
	}
	// Most file systems of Linux tell the cases apart, and need no listing. Of
	// other letters, there can also be two ways to write one.
	ascii := !strings.ContainsFunc(name, func(r rune) bool { return r >= utf8.RuneSelf })
	if ascii {
		if other := swapped(name); other == name || !same(other) {
			return name
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return name
	}
	folded := ""
	for _, e := range entries {
		switch {
		case e.Name() == name:
			return name
		case folded == "" && strings.EqualFold(e.Name(), name):
			folded = e.Name()
		}
	}
	switch {
	case folded != "":
		return folded
	case ascii:
		return name
	}
	for _, e := range entries {
		if strings.ContainsFunc(e.Name(), func(r rune) bool { return r >= utf8.RuneSelf }) && same(e.Name()) {
			return e.Name()
		}
	}
	return name
}

// swapped returns a name with its ASCII letters in the other case.
func swapped(name string) string {
	return strings.Map(func(r rune) rune {
		if 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' {
			return r ^ 0x20
		}
		return r
	}, name)
}
