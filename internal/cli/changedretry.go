package cli

import (
	"path/filepath"
	"reflect"
	"slices"

	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/report"
)

// withoutBreaking returns what the state before the change has when the files
// that were copied only for it to type-check are taken out of the packages
// that they can have broken: before is what tree has with all of them, and
// lint lints a tree without those of some directories. A package that
// type-checks then is as it says, and any other one as before says, since it
// can need what was taken out.
func withoutBreaking(before *findings, tree *changed.Tree, lint func(without []string) (*findings, *changed.Tree, error)) (*findings, error) {
	suspects, err := tree.Suspects(before.Untyped)
	if err != nil || len(suspects) == 0 {
		return before, err
	}
	found, other, err := lint(suspects)
	if err != nil {
		return nil, err
	}
	defer other.Close()
	// The same files are elsewhere in the other tree, and all that was found
	// there goes by their names. What a message says of them is already as
	// the working tree has it.
	eachString(reflect.ValueOf(found), func(s string) string { return tree.FromOther(other, s) })
	if before.OldGo != nil && found.OldGo != nil {
		found.OldGo = withoutBroken(before.OldGo, found.OldGo)
	}
	return withoutBroken(before, found), nil
}

// withoutBroken returns found, but what before has for the packages that do not
// type-check in found.
func withoutBroken(before, found *findings) *findings {
	after := *found
	after.Failed = union(found.Failed, before.Failed)
	after.ImportsUntyped = union(found.ImportsUntyped, before.ImportsUntyped)
	broken, wasBroken := dirsOf(after.Untyped), dirsOf(before.Untyped)
	if !slices.ContainsFunc(after.Untyped, func(f string) bool { return !wasBroken[filepath.Dir(f)] }) {
		return &after
	}
	inBroken := func(file string) bool { return broken[filepath.Dir(file)] }
	notInBroken := func(file string) bool { return !broken[filepath.Dir(file)] }
	issues := func(of []report.Issue, drop func(string) bool) []report.Issue {
		return slices.DeleteFunc(slices.Clone(of), func(is report.Issue) bool { return drop(is.Pos.Filename) })
	}
	merged := after
	merged.Issues = append(issues(after.Issues, inBroken), issues(before.Issues, notInBroken)...)
	report.Sort(merged.Issues)
	merged.Untyped = slices.DeleteFunc(slices.Clone(before.Untyped), notInBroken)
	merged.Errors = before.Errors
	return &merged
}

// eachString replaces every string that v holds with what f returns for it, so
// that no field with a path can be forgotten. Rewriting the JSON of v instead
// would miss the paths that JSON escapes.
func eachString(v reflect.Value, f func(string) string) {
	switch v.Kind() {
	case reflect.String:
		if v.CanSet() {
			v.SetString(f(v.String()))
		}
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			eachString(v.Elem(), f)
		}
	case reflect.Struct:
		for _, field := range v.Fields() {
			eachString(field, f)
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			eachString(v.Index(i), f)
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			value := reflect.New(v.Type().Elem()).Elem()
			value.Set(v.MapIndex(k))
			eachString(value, f)
			v.SetMapIndex(k, value)
		}
	}
}

func union(a, b []string) []string {
	out := slices.Concat(a, b)
	slices.Sort(out)
	return slices.Compact(out)
}

func dirsOf(files []string) map[string]bool {
	out := map[string]bool{}
	for _, f := range files {
		out[filepath.Dir(f)] = true
	}
	return out
}
