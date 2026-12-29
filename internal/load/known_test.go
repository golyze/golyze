package load

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func listWith(t *testing.T, o Options, env map[string]string) []*listed {
	t.Helper()
	all, err := listOwn(o, env)
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// sameWithKnown checks that a listing which takes the dependencies of an earlier
// one, but for those of the edited files, is the one that reads them all.
func sameWithKnown(t *testing.T, o Options, env map[string]string, before []*listed, edited []string) {
	t.Helper()
	want := listWith(t, o, env)
	o.Known = (&Graph{listed: before}).Known(edited)
	got := listWith(t, o, env)
	if len(got) != len(want) {
		t.Fatalf("%d packages with %d known, want %d", len(got), len(o.Known), len(want))
	}
	for i := range want {
		for _, d := range fieldDiffs(want[i], got[i]) {
			t.Errorf("with known dependencies: %s", d)
		}
	}
}

func TestKnownAfterEdit(t *testing.T) {
	root := realTempDir(t)
	files := map[string]string{
		"m/go.mod":     "module example.com/m\n\ngo 1.27\n\nrequire example.com/dep v0.0.0\n\nreplace example.com/dep => ../dep\n",
		"m/a/a.go":     "package a\n\nimport _ \"example.com/dep\"\n",
		"m/b/b.go":     "package b\n\nimport (\n\t_ \"example.com/m/a\"\n\t_ \"sort\"\n)\n",
		"dep/go.mod":   "module example.com/dep\n\ngo 1.27\n",
		"dep/dep.go":   "package dep\n",
		"dep/in/in.go": "package in\n",
	}
	writeFiles(t, root, files)
	o := Options{Dir: filepath.Join(root, "m"), Patterns: []string{"./..."}, Tests: true, Env: append(os.Environ(), "GOWORK=off", "GOFLAGS=")}
	env, _ := readGoEnv(o)
	before := listWith(t, o, env)
	if k := (&Graph{listed: before}).Known(nil); k["sort"] == nil || k["example.com/dep"] == nil || k["example.com/m/a"] != nil {
		t.Fatalf("known: %v", slices.Sorted(maps.Keys(k)))
	}
	for name, text := range map[string]string{
		// Its test makes copies of the packages between it and its import.
		"m/a/a_test.go": "package a_test\n\nimport _ \"example.com/m/b\"\n",
		"m/a/a.go":      "package a\n\nimport _ \"errors\"\n",
		"dep/dep.go":    "package dep\n\nimport _ \"example.com/dep/in\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			writeFiles(t, root, map[string]string{name: text})
			sameWithKnown(t, o, env, before, []string{filepath.Join(root, name)})
			if err := os.Remove(filepath.Join(root, name)); err != nil {
				t.Fatal(err)
			}
			if was, ok := files[name]; ok {
				writeFiles(t, root, map[string]string{name: was})
			}
		})
	}
}
