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

// Unreported says why u, or a package that it imports, directly or not, does
// not parse, when no report of its errors reaches the run. The importers that
// are linted say it at their imports, or the run would pass without having
// analyzed them. It is "" when a package reports the errors itself.
func (u *Unit) Unreported() string {
	switch {
	case u.Pkg.Reported:
		return ""
	case len(u.ParseErrors) > 0:
		return "syntax error in " + u.Pkg.PkgPath + ": " + describeParseError(u.ParseErrors[0])
	case len(u.broken) > 0:
		return u.broken[slices.Min(slices.Collect(maps.Keys(u.broken)))]
	}
	return ""
}

// describeParseError names the file without its directory: the text is in the
// cache, which checkouts share.
func describeParseError(err error) string {
	var list scanner.ErrorList
	if !errors.As(err, &list) || len(list) == 0 {
		return err.Error()
	}
	e := list[0]
	return fmt.Sprintf("%s:%d:%d: %s", filepath.Base(e.Pos.Filename), e.Pos.Line, e.Pos.Column, e.Msg)
}

// addBrokenImports reports the imports that lead to a package whose syntax
// errors no other package reports.
func (u *Unit) addBrokenImports(fset *token.FileSet) {
	if len(u.broken) == 0 {
		return
	}
	for _, f := range u.Files {
		for _, spec := range f.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}
			id, _ := importedID(u.Pkg, path)
			why := u.broken[id]
			// go/types has said why already.
			said := func(e types.Error) bool { return strings.HasPrefix(e.Msg, "could not import "+path+" (") }
			if why == "" || slices.ContainsFunc(u.TypeErrors, said) {
				continue
			}
			u.GoErrors = append(u.GoErrors, types.Error{Fset: fset, Pos: spec.Path.Pos(), Msg: "could not import " + path + " (" + why + ")"})
		}
	}
}
