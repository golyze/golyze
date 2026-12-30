package config

import (
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/golyze/golyze/internal/pathname"
)

// join is filepath.Join as the system reads a path: the parent of a symbolic link is
// that of what it leads to. By the text alone, ../.golyze.yaml in a module that is
// entered through a link names another file, or none.
func join(dir, name string) string {
	name = filepath.ToSlash(name)
	if filepath.IsAbs(name) {
		dir = filepath.VolumeName(name) + string(filepath.Separator)
		name = name[len(filepath.VolumeName(name)):]
	}
	for part := range strings.SplitSeq(name, "/") {
		switch part {
		case "", ".":
		case "..":
			if pathname.IsLink(dir) {
				dir = pathname.Real(dir)
			}
			dir = filepath.Dir(dir)
		default:
			dir = filepath.Join(dir, part)
		}
	}
	return dir
}

// absolute is filepath.Abs with join.
func absolute(name string) (string, error) {
	if filepath.IsAbs(name) {
		return join("", name), nil
	}
	dir, err := os.Getwd()
	return join(dir, name), err
}

// cleanGlob takes out of a glob what means nothing in a path: ./, //, x/../, and the
// slash of **/ at the end. The files have no path with any of these.
func cleanGlob(p string) string {
	if p == "" {
		return p // matches nothing, unlike "."
	}
	var parts []string
	for part := range strings.SplitSeq(p, "/") {
		last := ""
		if len(parts) > 0 {
			last = parts[len(parts)-1]
		}
		switch {
		case part == "" || part == ".":
		// ** can stand for no directory, so nothing says what is above it.
		case part == ".." && last != "" && last != ".." && !strings.Contains(last, "**"):
			parts = parts[:len(parts)-1]
		default:
			parts = append(parts, part)
		}
	}
	clean := path.Join(parts...)
	switch {
	case clean == "":
		return "**"
	case strings.HasSuffix(p, "/") && parts[len(parts)-1] != "**":
		return clean + "/"
	}
	return clean
}
