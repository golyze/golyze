package load

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/module"
)

// ResolveEmbed finds the files //go:embed patterns name in dir, following
// the rules the go command documents for embed: patterns are relative
// slash paths, a directory embeds its tree but for names starting with .
// or _ (unless the pattern has the all: prefix), and files may not be in
// another module, in version control directories, behind a symbolic link to a
// directory, or be irregular.
func ResolveEmbed(dir string, patterns []string) ([]string, error) {
	if len(patterns) == 0 {
		return nil, nil
	}
	set := map[string]bool{}
	for _, pattern := range patterns {
		glob, all := strings.CutPrefix(pattern, "all:")
		if _, err := path.Match(glob, ""); err != nil || !validEmbedPattern(glob) {
			return nil, fmt.Errorf("invalid embed pattern %s", pattern)
		}
		matches, err := filepath.Glob(filepath.Join(globQuote(dir), filepath.FromSlash(glob)))
		if err != nil {
			return nil, err
		}
		count := 0
		for _, match := range matches {
			rel := filepath.ToSlash(strings.TrimPrefix(match, dir+string(filepath.Separator)))
			if err := checkEmbedPath(dir, rel); err != nil {
				return nil, err
			}
			info, err := os.Lstat(match)
			if err != nil {
				return nil, err
			}
			switch {
			case info.Mode().IsRegular():
				set[rel] = true
				count++
			case info.IsDir():
				n := 0
				err := filepath.WalkDir(match, func(p string, d fs.DirEntry, err error) error {
					if err != nil {
						return err
					}
					r := filepath.ToSlash(strings.TrimPrefix(p, dir+string(filepath.Separator)))
					name := d.Name()
					if p != match {
						if err := checkEmbedPath(dir, r); err != nil {
							if d.IsDir() {
								return filepath.SkipDir
							}
							if name[0] == '.' || name[0] == '_' {
								return nil
							}
							return fmt.Errorf("pattern %s: %w", pattern, err)
						}
						if !all && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
							if d.IsDir() {
								return filepath.SkipDir
							}
							return nil
						}
					}
					if d.IsDir() {
						if p != match {
							if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil { //golyze:ignore local/moduleroot -- go leaves out a directory with any go.mod when it embeds files
								return filepath.SkipDir
							}
						}
						return nil
					}
					if !d.Type().IsRegular() {
						return nil
					}
					set[r] = true
					n++
					return nil
				})
				if err != nil {
					return nil, err
				}
				if n == 0 {
					return nil, fmt.Errorf("pattern %s: cannot embed directory %s: contains no embeddable files", pattern, rel)
				}
				count++
			default:
				return nil, fmt.Errorf("pattern %s: cannot embed irregular file %s", pattern, rel)
			}
		}
		if count == 0 {
			return nil, fmt.Errorf("pattern %s: no matching files found", pattern)
		}
	}
	out := make([]string, 0, len(set))
	for f := range set {
		out = append(out, f)
	}
	slices.Sort(out)
	return out, nil
}

// EmbedDirs returns the directories whose names decide what ResolveEmbed finds
// for the patterns, or why it fails: those that a pattern leads through, and
// those below a directory that it names. A go.mod or a file that comes or goes
// in one of them changes the answer, also when the pattern has no file now.
func EmbedDirs(dir string, patterns []string) []string {
	var dirs []string
	for _, pattern := range patterns {
		glob, all := strings.CutPrefix(pattern, "all:")
		if !validEmbedPattern(glob) {
			continue
		}
		reached := []string{dir}
		for elem := range strings.SplitSeq(glob, "/") {
			dirs = append(dirs, reached...)
			var next []string
			for _, d := range reached {
				entries, _ := os.ReadDir(d)
				for _, e := range entries {
					if ok, _ := path.Match(elem, e.Name()); !ok {
						continue
					}
					// filepath.Glob follows a link on the way to a file.
					if fi, err := os.Stat(filepath.Join(d, e.Name())); err == nil && fi.IsDir() {
						next = append(next, filepath.Join(d, e.Name()))
					}
				}
			}
			reached = next
		}
		for _, top := range reached {
			_ = filepath.WalkDir(top, func(p string, d fs.DirEntry, err error) error {
				if d == nil || !d.IsDir() {
					return nil
				}
				if name := d.Name(); p != top && (name == ".git" || !all && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_"))) {
					return filepath.SkipDir
				}
				if err != nil {
					return nil // called a second time, for a directory that cannot be read
				}
				dirs = append(dirs, p)
				return nil
			})
		}
	}
	slices.Sort(dirs)
	return slices.Compact(dirs)
}

func validEmbedPattern(p string) bool {
	return p != "." && fs.ValidPath(p)
}

// checkEmbedPath rejects a file go would not embed: in another module, in
// a version control directory, behind a symbolic link, or with a name module zips
// cannot hold.
func checkEmbedPath(dir, rel string) error {
	elems := strings.Split(rel, "/")
	for i, e := range elems {
		switch e {
		case ".git", ".hg", ".svn", ".bzr":
			return fmt.Errorf("cannot embed %s: in version control directory", rel)
		}
		if i < len(elems)-1 {
			parent := filepath.Join(dir, filepath.FromSlash(strings.Join(elems[:i+1], "/")))
			if info, err := os.Lstat(parent); err == nil && !info.IsDir() {
				return fmt.Errorf("cannot embed %s: in non-directory %s", rel, strings.Join(elems[:i+1], "/"))
			}
			if _, err := os.Stat(filepath.Join(parent, "go.mod")); err == nil { //golyze:ignore local/moduleroot -- go refuses any go.mod on the way to an embedded file
				return fmt.Errorf("cannot embed %s: in different module", rel)
			}
		}
	}
	if err := module.CheckFilePath(rel); err != nil {
		return fmt.Errorf("cannot embed %s: invalid name", rel)
	}
	return nil
}

func globQuote(dir string) string {
	if !strings.ContainsAny(dir, `*?[\`) {
		return dir
	}
	var b strings.Builder
	for _, r := range dir {
		if strings.ContainsRune(`*?[\`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

var _ = errors.New
