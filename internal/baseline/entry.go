// Package baseline reads and writes the committed record of the violations that
// a module already has, under .golyze at its root.
package baseline

import (
	"cmp"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/golyze/golyze/internal/escape"
)

// Entry is what the baseline counts violations by.
type Entry struct {
	// Dir is the package's directory from the module root, with slashes.
	Dir string
	// Test marks the code of the external test package (foo_test).
	Test bool
	// Decl is a declaration as Decls.At names it.
	Decl string
	// File is the FileName of the file that declares it, unless Decl has it. Without it,
	// files of builds that never have both would share a number. A judgment leaves it
	// out, and so do the records of older golyzes, whose entries are those of no file.
	File string
	// Rule is empty for a declaration as a whole, and in the file of a rule.
	Rule string
}

// Compare orders entries by directory, and in it by declaration and rule.
func (e Entry) Compare(o Entry) int {
	test := func(t bool) int {
		if t {
			return 1
		}
		return 0
	}
	return cmp.Or(cmp.Compare(e.Dir, o.Dir), test(e.Test)-test(o.Test), cmp.Compare(e.Decl, o.Decl), cmp.Compare(e.File, o.File), cmp.Compare(e.Rule, o.Rule))
}

const testMark = " [test]"

// String writes the entry as judgments have it, such as
// `internal/db:(*Client).Close:local/errcheck`. An import path has
// neither a colon nor a space, and a rule ID no colon.
func (e Entry) String() string {
	dir := e.Dir
	if e.Test {
		dir += testMark
	}
	decl := e.Decl
	if e.File != "" {
		decl += FileMark + e.File
	}
	if e.Rule == "" {
		return dir + ":" + decl
	}
	return dir + ":" + decl + ":" + e.Rule
}

// In returns the entry of a declaration in a file.
func (e Entry) In(file string) Entry {
	if !strings.Contains(e.Decl, FileMark) {
		e.File = FileName(file)
	}
	return e
}

// Anywhere returns the entry of a declaration whatever file it is in, as judgments
// have it.
func (e Entry) Anywhere() Entry {
	e.File = ""
	return e
}

// FileName returns the base name of the file that an entry is about, or "" when it names
// none.
func (e Entry) FileName() string {
	if e.File != "" {
		return e.File
	}
	_, file, _ := strings.Cut(e.Decl, FileMark)
	return file
}

// Older reports whether an entry of a record names no file, as an older golyze wrote it.
func (e Entry) Older() bool { return e.FileName() == "" }

// Printable reports whether a record can have the entry. A file name can have characters
// with which it cannot, such as a zero-width joiner.
func (e Entry) Printable() bool { return !escape.Needed(e.String()) }

// ParseEntry reads what String writes of an entry with a rule.
func ParseEntry(s string) (Entry, error) {
	first, last := strings.Index(s, ":"), strings.LastIndex(s, ":")
	if first == last {
		return Entry{}, fmt.Errorf(`"%s" is no entry (want <package directory>:<declaration>:<rule>)`, escape.Text(s))
	}
	e, err := parseDecl(s, s[:first], s[first+1:last])
	if err != nil {
		return Entry{}, err
	}
	e.Rule = s[last+1:]
	if linter, check, _ := strings.Cut(e.Rule, "/"); linter == "" || check == "" {
		return Entry{}, fmt.Errorf(`"%s" does not end with a rule ID`, escape.Text(s))
	}
	return e, nil
}

// parseKey reads what String writes of an entry without its rule. A file name in it
// can have a colon, as in init@a:b.go.
func parseKey(s string) (Entry, error) {
	dir, decl, found := strings.Cut(s, ":")
	if !found {
		return Entry{}, fmt.Errorf(`"%s" is no entry (want <package directory>:<declaration>)`, escape.Text(s))
	}
	return parseDecl(s, dir, decl)
}

// parseDecl checks the package and declaration that the argument s names.
func parseDecl(s, dir, decl string) (Entry, error) {
	e := Entry{Decl: decl}
	if name, file, found := strings.Cut(decl, FileMark); found && name != "" && !repeats(name) {
		e.Decl, e.File = name, file
	}
	e.Dir, e.Test = strings.CutSuffix(dir, testMark)
	switch {
	case e.Dir == "" || path.Clean(e.Dir) != e.Dir || !filepath.IsLocal(filepath.FromSlash(e.Dir)):
		return Entry{}, fmt.Errorf(`"%s" does not start with a package directory below the module root`, escape.Text(s))
	case e.Decl == "":
		return Entry{}, fmt.Errorf(`"%s" names no declaration`, escape.Text(s))
	case !isName(e.FileName()):
		return Entry{}, fmt.Errorf(`"%s" has a path after %s (want the name of a file in the package directory)`, escape.Text(s), FileMark)
	case escape.Needed(s):
		return Entry{}, fmt.Errorf("%+q has a character that cannot be printed", s)
	}
	return e, nil
}

// isName reports whether a file of an entry is a name alone, or none. A path could lead
// out of the module, and golyze looks for the file and its configuration.
func isName(file string) bool {
	return file == "" || file != "." && file != ".." && !strings.Contains(file, "/") && filepath.Base(file) == file
}

func printable(err error) error { return errors.New(escape.Text(err.Error())) }

// compare orders entries by package, so that those of one stand together.
func compare(a, b Entry) int {
	test := func(e Entry) int {
		if e.Test {
			return 1
		}
		return 0
	}
	return cmp.Or(cmp.Compare(a.Dir, b.Dir), cmp.Compare(test(a), test(b)), cmp.Compare(a.Decl, b.Decl), cmp.Compare(a.File, b.File), cmp.Compare(a.Rule, b.Rule))
}
