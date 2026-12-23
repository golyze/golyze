// Package baseline reads and writes the committed record of the violations
// that a module already has, under .golyze at its root.
package baseline

import (
	"cmp"
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// Entry is what the baseline counts violations by.
type Entry struct {
	// Dir is the package's directory from the module root, with slashes.
	Dir string
	// Test marks the code of the external test package (foo_test).
	Test bool
	// Decl is a declaration as Decls.At names it.
	Decl string
	Rule string
}

const testMark = " [test]"

// String writes the entry as files and commands have it, such as
// `internal/db:(*Client).Close:errcheck/unchecked-error`. An import path has
// neither a colon nor a space, and a rule ID no colon.
func (e Entry) String() string {
	dir := e.Dir
	if e.Test {
		dir += testMark
	}
	return dir + ":" + e.Decl + ":" + e.Rule
}

// ParseEntry reads what String writes.
func ParseEntry(s string) (Entry, error) {
	first, last := strings.Index(s, ":"), strings.LastIndex(s, ":")
	if first == last {
		return Entry{}, fmt.Errorf("%q is no entry (want <package directory>:<declaration>:<rule>)", s)
	}
	e := Entry{Dir: s[:first], Decl: s[first+1 : last], Rule: s[last+1:]}
	e.Dir, e.Test = strings.CutSuffix(e.Dir, testMark)
	linter, check, _ := strings.Cut(e.Rule, "/")
	switch {
	case e.Dir == "" || path.Clean(e.Dir) != e.Dir || !filepath.IsLocal(filepath.FromSlash(e.Dir)):
		return Entry{}, fmt.Errorf("%q does not start with a package directory below the module root", s)
	case e.Decl == "":
		return Entry{}, fmt.Errorf("%q names no declaration", s)
	case linter == "" || check == "":
		return Entry{}, fmt.Errorf("%q does not end with a rule ID", s)
	}
	return e, nil
}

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
