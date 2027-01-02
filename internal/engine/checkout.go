package engine

import (
	"bytes"
	"go/ast"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/cache"
)

// checkout is the repository that a run is in. Cache keys have the names of files as they
// are below it, so that another checkout with the same files, such as one that git
// worktree made, finds what golyze knows of them. The zero value shares nothing.
type checkout struct {
	dir string
	// original is the one that dir is a copy of, which has the configurations.
	original string
}

func checkoutOf(o Options) checkout {
	dir, err := filepath.Abs(o.Dir)
	if err != nil {
		return checkout{}
	}
	if o.CopyBelow == "" {
		return checkout{dir: repositoryOf(dir)}
	}
	original := repositoryOf(strings.TrimPrefix(dir, o.CopyBelow))
	if original == "" {
		return checkout{}
	}
	return checkout{dir: filepath.Join(o.CopyBelow, original), original: original}
}

// repositoryOf returns the nearest directory from dir upwards with a .git, which is a file
// in a worktree, or "".
func repositoryOf(dir string) string {
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			return ""
		}
		dir = up
	}
}

// name is what a key has for the name of a file.
func (c checkout) name(path string) string {
	for _, dir := range []string{c.dir, c.original} {
		if rel, ok := below(dir, path); ok {
			return "\x00" + rel
		}
	}
	return path
}

// below returns what follows dir in the name of dir or of a file in it.
func below(dir, path string) (string, bool) {
	rel, ok := strings.CutPrefix(path, dir)
	return rel, ok && dir != "" && (rel == "" || os.IsPathSeparator(rel[0]))
}

// key is that of an entry for a package with the key k. own is pkgEntry.Own.
func (c checkout) key(k cache.Key, own bool) cache.Key {
	if !own {
		return k
	}
	return cache.NewHasher("checkout").Key(k).String(c.dir).Sum()
}

// namesAbsolute reports whether a //line directive in the files has an absolute name, which
// stays the same in every checkout.
func namesAbsolute(files []*ast.File) bool {
	for _, f := range files {
		for _, g := range f.Comments {
			for _, c := range g.List {
				name, ok := strings.CutPrefix(c.Text[2:], "line ")
				if ok && filepath.IsAbs(strings.TrimSpace(name)) {
					return true
				}
			}
		}
	}
	return false
}

// shareable reports whether moveTo makes an entry the one that a run in another checkout
// would write. It cannot where the directory is not the start of a name, such as in a fact
// or a string that a finding quotes. What is at a name outside the checkout can be
// something else for another one, which has other directories beside it.
func (e *pkgEntry) shareable(o outcome) bool {
	if e.Checkout == "" {
		return true // the names in the key are absolute
	}
	if e.Config != (cache.Key{}) {
		return false
	}
	for _, b := range [][]byte{e.Surface.Beyond, e.Facts.Encoded, e.Facts.ByObject, e.Refs} {
		if bytes.Contains(b, []byte(e.Checkout)) {
			return false
		}
	}
	m := mover{from: e.Checkout, to: e.Checkout}
	m.outcome(&o)
	return !m.failed
}

// moveTo gives an entry of a run in another checkout the names that its files have in the
// one in dir.
func (e *cachedPackage) moveTo(dir string) {
	if from := e.Checkout; from != dir && from != "" {
		m := mover{from: from, to: dir}
		m.outcome(&e.outcome)
	}
	e.Checkout = dir
}

// mover changes the names of files in one directory to those in another. It writes nothing
// when both are the same.
type mover struct {
	from, to string
	failed   bool
}

func (m *mover) outcome(o *outcome) {
	m.move(reflect.ValueOf(o).Elem())
	for _, is := range o.Issues {
		m.move(reflect.ValueOf(is.OfferedFix()))
	}
}

// textFields are those of an outcome that can quote the source. One that starts with the
// directory may do so in every checkout, and an edit then writes it to a file.
var textFields = []string{"Text", "Note", "LeftOut"}

// move changes the strings that v leads to. It finds them by reflection, so that it cannot
// miss those of a field that is added later.
func (m *mover) move(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		if s := v.String(); strings.Contains(s, m.from) || isName(s) {
			if moved := m.name(s); m.to != m.from {
				v.SetString(moved)
			}
		}
	case reflect.Struct:
		for i := range v.NumField() {
			switch f := v.Type().Field(i); {
			case slices.Contains(textFields, f.Name):
				s := v.Field(i).String()
				// nearName writes the last name of the directory alone.
				near := " " + filepath.Base(m.from) + "/"
				m.failed = m.failed || strings.Contains(s, m.from) || strings.Contains(s, near) || isName(s)
			case f.IsExported():
				m.move(v.Field(i))
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			m.move(v.Index(i))
		}
	case reflect.Pointer:
		if !v.IsNil() {
			m.move(v.Elem())
		}
	}
}

// isName reports whether s can be the absolute name of a file, and is no comment.
func isName(s string) bool { return filepath.IsAbs(s) && !strings.HasPrefix(s, "//") }

// name moves the names in s, which can have several with a zero byte in between, as
// report.Issue.ReportedIn has.
func (m *mover) name(s string) string {
	names := strings.Split(s, "\x00")
	for i, name := range names {
		rel, ok := below(m.from, name)
		if ok {
			names[i] = m.to + rel
			name = rel
		}
		m.failed = m.failed || strings.Contains(name, m.from) || !ok && isName(name)
	}
	return strings.Join(names, "\x00")
}
