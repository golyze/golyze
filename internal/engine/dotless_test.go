package engine

import (
	"slices"
	"strings"
	"testing"
)

// staticcheck takes an import path without a dot for one of the standard library.
func TestDeprecatedInAModuleWithoutADot(t *testing.T) {
	const lib = "package a\n\n// Old is old.\n//\n// Deprecated: use New.\nfunc Old() {}\n"
	const use = "package c\n\nimport (\n\t\"io\"\n\t\"io/ioutil\"\n\n\t\"LIB\"\n)\n\nfunc F(r io.Reader) {\n\ta.Old()\n\t_, _ = ioutil.ReadAll(r)\n}\n"
	for _, tc := range []struct {
		name, path string
		files      map[string]string
	}{
		{"the same module", "myapp/a", map[string]string{"go.mod": "module myapp\n\ngo 1.25\n", "a/a.go": lib}},
		{"another module", "lib/a", map[string]string{
			"go.mod":     "module myapp\n\ngo 1.25\n\nrequire lib v0.0.0\n\nreplace lib => ./lib\n",
			"lib/go.mod": "module lib\n\ngo 1.25\n",
			"lib/a/a.go": lib,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, cacheDir := t.TempDir(), t.TempDir()
			tc.files[".golyze.yaml"] = "rules:\n  staticcheck/SA1019: error\n"
			tc.files["c/c.go"] = strings.Replace(use, "LIB", tc.path, 1)
			writeTree(t, dir, tc.files)
			for run := range 3 {
				if run == 2 { // c is checked with what is stored of a
					writeTree(t, dir, map[string]string{"c/c.go": tc.files["c/c.go"] + "\n// More.\n"})
				}
				found, _ := lintTree(t, dir, cacheDir)
				// Of io/ioutil, staticcheck's list has the package and not ReadAll.
				if len(found) != 2 || !slices.ContainsFunc(found, func(s string) bool { return strings.HasPrefix(s, "c/c.go:5:") }) ||
					!slices.ContainsFunc(found, func(s string) bool { return strings.Contains(s, tc.path+".Old is deprecated: use New.") }) {
					t.Errorf("run %d: %q", run, found)
				}
			}
		})
	}
}
