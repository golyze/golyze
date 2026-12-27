package load

import "testing"

// go lists copies of the dependencies of a main package with a profile, and
// ImportMap names the copy that mergeCopies drops.
func TestStatedOfMergedCopy(t *testing.T) {
	g := build([]*listed{
		{ImportPath: "lib", Name: "lib", GoFiles: []string{"/lib/l.go"}},
		{ImportPath: "lib [x]", Name: "lib", GoFiles: []string{"/lib/l.go"}},
		{ImportPath: "gone"},
		{ImportPath: "x", Name: "main", GoFiles: []string{"/x/x.go"},
			Imports: []string{"gone", "lib [x]"}, ImportMap: map[string]string{"lib": "lib [x]"}},
	}, false, nil)
	g.ByID["gone"].Errors = []string{"no Go files", "another"}
	x := g.ByID["x"]
	for path, want := range map[string]Stated{
		"lib":   {Name: "lib"},
		"gone":  {Unbuilt: "no Go files"},
		"other": {},
	} {
		if got := x.Stated(path); got != want {
			t.Errorf("Stated(%q) = %#v, want %#v", path, got, want)
		}
	}
	if x.Import("lib") != g.ByID["lib"] {
		t.Errorf("Import(lib) = %v, want the package that is kept", x.Import("lib"))
	}
}
