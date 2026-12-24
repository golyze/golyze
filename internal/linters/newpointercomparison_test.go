package linters

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

const newPointerTestify = `package assert

type TestingT interface{ Errorf(format string, args ...any) }

type Assertions struct{}

func (*Assertions) ErrorIs(err, target error, msgAndArgs ...any) bool    { return false }
func (*Assertions) NotErrorIs(err, target error, msgAndArgs ...any) bool { return false }

func ErrorIs(t TestingT, err, target error, msgAndArgs ...any) bool                  { return false }
func ErrorIsf(t TestingT, err, target error, msg string, args ...any) bool           { return false }
func NotErrorIs(t TestingT, err, target error, msgAndArgs ...any) bool               { return false }
func NotErrorIsf(t TestingT, err, target error, msg string, args ...any) bool        { return false }
func Equal(t TestingT, expected, actual any, msgAndArgs ...any) bool                 { return false }
`

const newPointerLib = `package lib

type Plain struct{ Code int }

func (*Plain) Error() string { return "" }
`

// Only another type of the package has an Is method, which is unexported, as
// in package net.
const newPointerMixed = `package mixed

type Op struct{ Code int }

func (*Op) Error() string { return "" }

type canceled struct{}

func (canceled) Error() string   { return "" }
func (canceled) Is(error) bool   { return true }
`

const newPointerOtherIs = `package otheris

type Op struct{ Code int }

func (*Op) Error() string { return "" }

type Set struct{}

// errors.Is does not call an Is of another signature.
func (Set) Is(int) bool { return false }
`

// The type is of hidden, which package a does not import.
const newPointerAlias = `package alias

import "hidden"

type Plain = hidden.Plain
`

const newPointerHidden = `package hidden

type Plain struct{ Code int }

func (*Plain) Error() string { return "" }
`

const newPointerCases = `package a

import (
	"alias"
	"errors"
	"lib"
	"mixed"
	"net"
	"os"
	"otheris"

	"github.com/stretchr/testify/assert"
)

type E struct{ code int }

func (*E) Error() string { return "" }

type accepts struct{ code int }

func (*accepts) Error() string { return "" }

func (*accepts) Is(target error) bool {
	_, ok := target.(*accepts)
	return ok
}

type embeds struct{ *accepts }

type empty struct{}

func (*empty) Error() string { return "" }

type nested struct {
	a empty
	b [0]int
	c [3]struct{}
}

func (*nested) Error() string { return "" }

type id int

func (id) Error() string { return "" }

func compare(p *E, n *int, v any, z *empty, w *nested, a *accepts) {
	_ = p == &E{}            // want "^== with the address of a new value is always false$"
	_ = &E{code: 1} != p     // want "^!= with the address of a new value is always true$"
	_ = v == new(E)          // want "is always false"
	_ = n != (new(int))      // want "is always true"
	_ = n == new(42)         // want "is always false"
	_ = &E{} == (&E{})       // want "is always false"
	_ = a == &accepts{}      // want "is always false"
	_ = &[]int{} == v        // want "is always false"
	_ = z == &empty{}
	_ = z == new(empty)
	_ = w == &nested{}
	_ = p == nil
	q := &E{}
	_ = p == q
	switch p {
	case q, &E{}: // want "^this case never matches, since it is the address of a new value$"
	case new(E): // want "this case never matches"
	}
	switch z {
	case &empty{}:
	}
	switch {
	case p == &E{}: // want "is always false"
	}
}

func generic[T any, U interface{ *E | *int }](p *T, v any) {
	_ = p == new(T)
	_ = v == &struct{ t T }{}
	_ = v == &struct { // want "is always false"
		t T
		n int
	}{}
}

func is(t assert.TestingT, a *assert.Assertions, err error) {
	_ = errors.Is(err, &E{})       // want "^errors.Is is always false for the address of a new value; to match the type, use errors.As$"
	_ = errors.Is(err, new(id))    // want "errors.Is is always false"
	_ = errors.Is(err, &lib.Plain{}) // want "errors.Is is always false"
	_ = errors.Is(err, &otheris.Op{}) // want "errors.Is is always false"
	_ = errors.Is(err, &os.LinkError{}) // want "errors.Is is always false"
	_ = errors.Is(err, &os.PathError{}) // want "errors.Is is always false"
	_ = errors.Is(err, &alias.Plain{})
	_ = errors.Is(err, &accepts{})
	_ = errors.Is(err, &embeds{})
	_ = errors.Is(err, &empty{})
	_ = errors.Is(err, &mixed.Op{})
	_ = errors.Is(err, &net.OpError{})
	_ = errors.Is(&E{}, err)
	_ = errors.As(err, new(*E))
	assert.ErrorIs(t, err, &E{})         // want "^ErrorIs always fails for the address of a new value; to match the type, use ErrorAs$"
	assert.ErrorIsf(t, err, &E{}, "x")   // want "ErrorIs always fails"
	assert.NotErrorIs(t, err, &E{})      // want "^NotErrorIs always passes for the address of a new value; to match the type, use NotErrorAs$"
	assert.NotErrorIsf(t, err, &E{}, "") // want "NotErrorIs always passes"
	a.ErrorIs(err, &E{})                 // want "ErrorIs always fails"
	(*assert.Assertions).NotErrorIs(a, err, &E{}) // want "NotErrorIs always passes"
	assert.ErrorIs(t, err, &accepts{})
	assert.ErrorIs(t, &E{}, err)
	assert.Equal(t, &E{}, err)
}
`

func TestNewPointerComparison(t *testing.T) {
	dir, cleanup, err := analysistest.WriteFiles(map[string]string{
		"a/a.go":           newPointerCases,
		"alias/alias.go":   newPointerAlias,
		"hidden/hidden.go": newPointerHidden,
		"github.com/stretchr/testify/assert/assert.go": newPointerTestify,
		"lib/lib.go":         newPointerLib,
		"mixed/mixed.go":     newPointerMixed,
		"otheris/otheris.go": newPointerOtherIs,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	analysistest.Run(t, dir, newPointerComparisonCheck().Analyzer, "a")
}

// TestStdWithIs keeps stdWithIs in step with the standard library.
func TestStdWithIs(t *testing.T) {
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(strings.TrimSpace(string(out)), "src")
	found := map[string]bool{}
	fset := token.NewFileSet()
	err = filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); name == "testdata" || name == "vendor" || name == "internal" || path == filepath.Join(src, "cmd") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if ok && fn.Recv != nil && fn.Name.Name == "Is" && types.ExprString(fn.Type.Params.List[0].Type) == "error" {
				rel, err := filepath.Rel(src, filepath.Dir(path))
				if err != nil {
					return err
				}
				found[filepath.ToSlash(rel)] = true
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(found)); !slices.Equal(got, stdWithIs) {
		t.Errorf("packages with an Is method are %v, stdWithIs is %v", got, stdWithIs)
	}
}
