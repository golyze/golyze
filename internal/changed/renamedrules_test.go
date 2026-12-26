package changed

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenamedAnalyzers(t *testing.T) {
	const (
		file = ".golyze/rules/rules.go"
		code = "package rules\n\nimport \"golang.org/x/tools/go/analysis\"\n\n//golyze:ignore local/x once\nvar all = []*analysis.Analyzer{{Name: \"x\"}, {Name: \"y\", Doc: \"y\"}, {Name: \"a\"}}\n"
	)
	for _, tc := range []struct {
		name  string
		edits []string
		want  string
	}{
		{"one", []string{`Name: "x"`, `Name: "z"`, "local/x", "local/z"}, "x:z"},
		{"a comment with the old ID", []string{`Name: "x"`, `Name: "z"`}, "x:z"},
		{"two", []string{`Name: "x"`, `Name: "z"`, `Name: "a"`, `Name: "c"`}, "a:c x:z"},
		{"the old ID of another one", []string{`Name: "x"`, `Name: "y"`, `Name: "y"`, `Name: "z"`, "local/x", "local/y"}, "x:y y:z"},
		{"a comment that another one has now", []string{`Name: "y"`, `Name: "x"`, `Name: "x"`, `Name: "z"`}, ""},
		{"a swap beside another one", []string{`Name: "x"`, `Name: "y"`, `Name: "y"`, `Name: "x"`, `Name: "a"`, `Name: "c"`, "local/x", "local/y"}, "a:c x:y y:x"},
		{"more than the name", []string{`Name: "x"`, `Name: "z"`, `Doc: "y"`, `Doc: "d"`}, ""},
		{"none", []string{"once", "twice"}, ""},
		{"an empty name", []string{`Name: "x"`, `Name: ""`}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepo(t, map[string]string{file: code})
			ref := r.reference("HEAD")
			r.write(map[string]string{file: strings.NewReplacer(tc.edits...).Replace(code)})
			diff, err := r.Diff(ref)
			if err != nil {
				t.Fatal(err)
			}
			found, err := r.RenamedRules(ref, diff)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, f := range found {
				got = append(got, fmt.Sprintf("%s:%s", f.Old, f.New))
			}
			if strings.Join(got, " ") != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRenamedAnalyzersOfMovedRules(t *testing.T) {
	const (
		code  = "package rules\n\nimport \"golang.org/x/tools/go/analysis\"\n\nvar all = []*analysis.Analyzer{{Name: \"x\", Doc: \"does what it always did\"}}\n"
		other = "package rules\n\n// more is in every case as it was.\nfunc more() {}\n"
		mod   = "module rules\n\ngo 1.27\n"
	)
	for _, tc := range []struct {
		name string
		// moved are the files that the change takes from .golyze/rules to
		// top/.golyze/rules, and there is what was there before.
		moved []string
		there map[string]string
		want  int
	}{
		{"as a whole", []string{"go.mod", "rules.go", "more.go"}, nil, 1},
		{"without a file", []string{"go.mod", "rules.go"}, nil, 0},
		{"among others", []string{"go.mod", "rules.go", "more.go"}, map[string]string{"top/.golyze/rules/own.go": "package rules\n"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{".golyze/rules/go.mod": mod, ".golyze/rules/rules.go": code, ".golyze/rules/more.go": other}
			maps.Copy(files, tc.there)
			r := newRepo(t, files)
			ref := r.reference("HEAD")
			if err := os.MkdirAll(filepath.Join(r.Root, "top/.golyze/rules"), 0o755); err != nil {
				t.Fatal(err)
			}
			for _, name := range tc.moved {
				r.run("mv", ".golyze/rules/"+name, "top/.golyze/rules/"+name)
			}
			r.write(map[string]string{"top/.golyze/rules/rules.go": strings.Replace(code, `Name: "x"`, `Name: "z"`, 1)})
			diff, err := r.Diff(ref)
			if err != nil {
				t.Fatal(err)
			}
			found, err := r.RenamedRules(ref, diff)
			if err != nil {
				t.Fatal(err)
			}
			if len(found) != tc.want {
				t.Errorf("got %v, want %d", found, tc.want)
			}
		})
	}
}
