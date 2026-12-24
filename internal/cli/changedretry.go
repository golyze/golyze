package cli

import (
	"encoding/json"
	"path/filepath"
	"slices"

	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/engine"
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
	// there goes by their names.
	data, err := json.Marshal(found)
	if err != nil {
		return nil, err
	}
	var after findings
	if err := json.Unmarshal([]byte(tree.FromOther(other, string(data))), &after); err != nil {
		return nil, err
	}
	broken, wasBroken := dirsOf(after.Untyped), dirsOf(before.Untyped)
	if !slices.ContainsFunc(after.Untyped, func(f string) bool { return !wasBroken[filepath.Dir(f)] }) {
		return &after, nil
	}
	inBroken := func(file string) bool { return broken[filepath.Dir(file)] }
	notInBroken := func(file string) bool { return !broken[filepath.Dir(file)] }
	issues := func(of []report.Issue, drop func(string) bool) []report.Issue {
		return slices.DeleteFunc(slices.Clone(of), func(is report.Issue) bool { return drop(is.Pos.Filename) })
	}
	suppressions := func(of []engine.Suppression, drop func(string) bool) []engine.Suppression {
		return slices.DeleteFunc(slices.Clone(of), func(s engine.Suppression) bool { return drop(s.Pos.Filename) })
	}
	merged := after
	merged.Issues = append(issues(after.Issues, inBroken), issues(before.Issues, notInBroken)...)
	report.Sort(merged.Issues)
	merged.Suppressions = append(suppressions(after.Suppressions, inBroken), suppressions(before.Suppressions, notInBroken)...)
	merged.Untyped = slices.DeleteFunc(slices.Clone(before.Untyped), notInBroken)
	merged.Errors = before.Errors
	return &merged, nil
}

func dirsOf(files []string) map[string]bool {
	out := map[string]bool{}
	for _, f := range files {
		out[filepath.Dir(f)] = true
	}
	return out
}
