package cli

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/lettercase"
)

// targetPath returns an argument that names files, for a command in dir, by the path
// that git, the globs of a configuration and the baseline know them by: without a
// symbolic link inside the repository, and as the disk spells it.
func targetPath(dir, arg string) string {
	return lettercase.Target(dir, withoutLinks(dir, arg))
}

// withoutLinks returns an argument that goes through a link to a directory of the
// repository with the path of that directory. go takes the link for a package of its
// own. Out of the repository, the directory has no other name than that of the link.
func withoutLinks(dir, arg string) string {
	if arg == "" {
		return arg
	}
	// A pattern starts at the last directory before its "...".
	start, rest := arg, ""
	if i := strings.Index(arg, "..."); i >= 0 {
		i = strings.LastIndexAny(arg[:i], `/`+string(filepath.Separator)) + 1
		start, rest = arg[:i], arg[i:]
	}
	written := filepath.Clean(start)
	if !filepath.IsAbs(written) {
		written = filepath.Join(dir, written)
	}
	fi, err := os.Stat(written)
	if err != nil {
		return arg // such as an import path
	}
	if !fi.IsDir() {
		// A file that is a link is in the package beside it.
		written, rest = filepath.Dir(written), filepath.Base(written)
	}
	real, err := filepath.EvalSymlinks(written)
	if err != nil {
		return arg
	}
	to := spelledFrom(dir, real)
	if to == written {
		return arg
	}
	if in, err := filepath.Rel(config.Repository(dir), real); err != nil || !filepath.IsLocal(in) {
		return arg
	}
	rel, err := filepath.Rel(dir, to)
	if err != nil {
		return arg
	}
	if rel = filepath.ToSlash(rel); rel != "." && filepath.IsLocal(rel) {
		rel = "./" + rel
	}
	if rest == "" {
		return rel
	}
	return rel + "/" + rest
}

// spelledFrom returns real, a directory without symbolic links, with the links that
// dir was entered through: go refuses a path that does not start as its own does.
func spelledFrom(dir, real string) string {
	for at := dir; ; at = filepath.Dir(at) {
		if rel, err := filepath.Rel(config.RealDir(at), real); err == nil && filepath.IsLocal(rel) {
			return filepath.Join(at, rel)
		}
		if at == filepath.Dir(at) {
			return real
		}
	}
}
