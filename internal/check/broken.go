package check

import (
	"errors"
	"fmt"
	"go/scanner"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// unreported is what a package passes to its importers when it, or a package
// that it imports, directly or not, does not parse.
type unreported struct {
	why string
	// in are the directories of the targets that report it, each followed by a
	// NUL, or "" when no package does (see report.Issue.ReportedIn).
	in string
}

// ImportError is an issue at an import that leads to a package that does not
// parse, that has a type error, or that go cannot build.
type ImportError struct {
	types.Error
	ReportedIn string
}

// unreported returns what u passes to its importers.
func (u *Unit) unreported() unreported {
	var out unreported
	switch {
	case len(u.ParseErrors) > 0:
		out.why = "syntax error in " + u.Pkg.PkgPath + ": " + describeParseError(u.ParseErrors[0])
	case len(u.broken) > 0:
		ids := slices.Sorted(maps.Keys(u.broken))
		out = u.broken[ids[0]]
		// One that nothing reports must not stand behind one that is.
		if i := slices.IndexFunc(ids, func(id string) bool { return u.broken[id].in == "" }); i >= 0 {
			out = u.broken[ids[i]]
		}
	default:
		return out
	}
	if u.Pkg.Reported {
		out.in += u.Pkg.Dir + "\x00"
	}
	return out
}

// describeParseError is the text of a syntax error for a finding at an import.
func describeParseError(err error) string {
	var list scanner.ErrorList
	if !errors.As(err, &list) || len(list) == 0 {
		return err.Error()
	}
	return shortError(list[0].Pos, list[0].Msg)
}

// shortError names the file without its directory: the text is in the cache, which
// checkouts share.
func shortError(at token.Position, msg string) string {
	return fmt.Sprintf("%s:%d:%d: %s", filepath.Base(at.Filename), at.Line, at.Column, msg)
}

// addBrokenImports makes the issues at the imports that lead to a package with
// syntax errors, to one that go cannot build, or to a type error that no target
// reports.
func (u *Unit) addBrokenImports(fset *token.FileSet) {
	if len(u.broken)+len(u.wrong) == 0 && !u.Pkg.ImportsBroken() {
		return
	}
	for _, f := range u.Files {
		for _, spec := range f.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}
			id, _ := importedID(u.Pkg, path)
			broken, ok := u.broken[id]
			if ok {
				// A package without a name, which its syntax error took, has an error
				// of go/types too, which says neither where it is nor who reports it.
				u.TypeErrors = slices.DeleteFunc(u.TypeErrors, func(e types.Error) bool {
					return e.Msg == "could not import "+path+` (invalid package name: "")`
				})
			}
			// go/types has said why already.
			said := func(e types.Error) bool { return strings.HasPrefix(e.Msg, "could not import "+path+" (") }
			msg, in := "could not import "+path+" ("+broken.why+")", broken.in
			if !ok {
				stated := u.Pkg.Stated(path)
				msg, in = stated.Broken, stated.ReportedIn
				if why := u.wrong[id]; msg == "" && why != "" {
					msg = "could not import " + path + " (" + why + ")"
				}
			}
			if msg == "" || slices.ContainsFunc(u.TypeErrors, said) {
				continue
			}
			u.BrokenImports = append(u.BrokenImports, ImportError{types.Error{Fset: fset, Pos: spec.Path.Pos(), Msg: msg}, in})
		}
	}
}
