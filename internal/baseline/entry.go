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
	// Rule is empty for a declaration as a whole, and in the file of a rule.
	Rule string
}

const testMark = " [test]"

// String writes the entry as judgments have it, such as
// `internal/db:(*Client).Close:errcheck/unchecked-error`. An import path has
// neither a colon nor a space, and a rule ID no colon.
func (e Entry) String() string {
	dir := e.Dir
	if e.Test {
		dir += testMark
	}
	if e.Rule == "" {
		return dir + ":" + e.Decl
	}
	return dir + ":" + e.Decl + ":" + e.Rule
}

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
	e.Dir, e.Test = strings.CutSuffix(dir, testMark)
	switch {
	case e.Dir == "" || path.Clean(e.Dir) != e.Dir || !filepath.IsLocal(filepath.FromSlash(e.Dir)):
		return Entry{}, fmt.Errorf(`"%s" does not start with a package directory below the module root`, escape.Text(s))
	case e.Decl == "":
		return Entry{}, fmt.Errorf(`"%s" names no declaration`, escape.Text(s))
	case escape.Needed(s):
		return Entry{}, fmt.Errorf("%+q has a character that cannot be printed", s)
	}
	return e, nil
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
	return cmp.Or(cmp.Compare(a.Dir, b.Dir), cmp.Compare(test(a), test(b)), cmp.Compare(a.Decl, b.Decl), cmp.Compare(a.Rule, b.Rule))
}
