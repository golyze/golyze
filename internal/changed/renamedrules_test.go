package changed

import (
	"fmt"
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
