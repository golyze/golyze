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
func sameWithKnown(t *testing.T, o Options, env map[string]string, before *Graph, edited []string) {
	t.Helper()
	want := listWith(t, o, env)
	o.Known = before.Known(edited)
	if o.Known.goVersion != env["GOVERSION"] {
		t.Fatalf("the known packages are of Go %q, and not used", o.Known.goVersion)
	}
	got := listWith(t, o, env)
	if len(got) != len(want) {
		t.Fatalf("%d packages with %d known, want %d", len(got), len(o.Known.packages), len(want))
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
	env := ReadGoEnv(o)
	g, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	b, err := g.Listing(o.Tests)
	if err != nil {
		t.Fatal(err)
	}
	before, err := Reload(b, o)
	if err != nil {
		t.Fatal(err)
	}
	k := before.Known(nil)
	if p := k.packages; p["sort"] == nil || p["example.com/dep"] == nil || p["example.com/m/a"] != nil {
		t.Errorf("known: %v", slices.Sorted(maps.Keys(p)))
	}
	c := startOwnContext(o)
	defer c.stop()
	of := o
	of.Known = k
	if l, err := newOwnLister(of, env, c); err != nil || l.o.Known == nil {
		t.Errorf("the known packages are not used: %v", err)
	}
	of.Known = &Known{goVersion: "go1.26.9", packages: k.packages}
	if l, err := newOwnLister(of, env, c); err != nil || l.o.Known != nil {
		t.Errorf("packages of another Go are used: %v", err)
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
