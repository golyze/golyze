package changed

import (
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"golang.org/x/mod/modfile"
)

// importPaths says what import paths of the reference are called now: those of
// packages that moved, and those of modules that got another path, which start
// the paths of all their packages.
type importPaths struct{ packages, modules map[string]string }

// renamedPaths returns the import paths that the change renamed. d is the
// difference between ref and the working tree.
func (r *Repo) renamedPaths(ref Reference, d *Diff) (importPaths, error) {
	out := importPaths{map[string]string{}, map[string]string{}}
	m, err := r.movesTo(ref, d)
	if err != nil {
		return out, err
	}
	before := map[string]string{} // the module path, by the directory at the reference
	pathBefore := func(dir string) (string, error) {
		if known, ok := before[dir]; ok {
			return known, nil
		}
		data, err := r.contents(ref, []string{path.Join(dir, "go.mod")})
		if err != nil {
			return "", err
		}
		before[dir] = modfile.ModulePath(data[0])
		return before[dir], nil
	}
	pathNow := func(dir string) string {
		data, _ := os.ReadFile(filepath.Join(r.Root, dir, "go.mod"))
		return modfile.ModulePath(data)
	}
	// Sorted, since two modules can have had one path.
	for _, name := range slices.Sorted(maps.Keys(d.files)) {
		f := d.files[name]
		if path.Base(name) != "go.mod" || f.old == "" || path.Base(f.old) != "go.mod" {
			continue
		}
		was, err := pathBefore(path.Dir(f.old))
		if err != nil {
			return out, err
		}
		if now := pathNow(path.Dir(name)); was != "" && now != "" && was != now {
			out.modules[was] = now
		}
	}
	above := func(dir string, has func(string) bool) (string, bool) {
		for ; !has(dir); dir = path.Dir(dir) {
			if dir == "." {
				return "", false
			}
		}
		return dir, true
	}
	for _, from := range slices.Sorted(maps.Keys(m.to)) {
		to := m.to[from]
		oldMod, ok := above(from, func(dir string) bool { return m.hasMod[dir] })
		newMod, okNow := above(to, func(dir string) bool { return isFile(filepath.Join(r.Root, dir, "go.mod")) })
		if !ok || !okNow {
			continue
		}
		was, err := pathBefore(oldMod)
		if err != nil {
			return out, err
		}
		now := pathNow(newMod)
		if was == "" || now == "" {
			continue
		}
		in := func(module, top, dir string) string {
			if top == "." {
				return path.Join(module, dir)
			}
			return path.Join(module, strings.TrimPrefix(dir, top))
		}
		if was, now = in(was, oldMod, from), in(now, newMod, to); was != now {
			out.packages[was] = now
		}
	}
	return out, nil
}

const importPathPattern = `[\pL\pN_~.+-]+(?:/[\pL\pN_~.+-]+)+`

var (
	importPath = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(importPathPattern) })
	quotedPath = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`"` + importPathPattern + `"`) })
)

// message returns a message of the reference with the paths as they are now. A
// path can have a name of the package after it, as in example.com/m/util.Old.
func (p importPaths) message(text string) string {
	if len(p.packages)+len(p.modules) == 0 {
		return text
	}
	return importPath().ReplaceAllStringFunc(text, p.of)
}

// lines does it for the text of a file, where only a string is a path.
func (p importPaths) lines(data []byte) []byte {
	if len(p.packages)+len(p.modules) == 0 {
		return data
	}
	return quotedPath().ReplaceAllFunc(data, func(s []byte) []byte {
		return []byte(`"` + p.of(string(s[1:len(s)-1])) + `"`)
	})
}

func (p importPaths) of(word string) string {
	// The last element of a path can have dots too, so the longest goes first.
	for end := len(word); end > strings.LastIndex(word, "/"); end = strings.LastIndex(word[:end], ".") {
		was, test := strings.CutSuffix(word[:end], "_test")
		if now, ok := p.packages[was]; ok {
			if test {
				now += "_test"
			}
			return now + word[end:]
		}
		if now, ok := p.modules[was]; ok {
			if test {
				now += "_test"
			}
			return now + word[end:]
		}
	}
	for dir := path.Dir(word); dir != "."; dir = path.Dir(dir) {
		if now, ok := p.modules[dir]; ok {
			return now + strings.TrimPrefix(word, dir)
		}
	}
	return word
}
