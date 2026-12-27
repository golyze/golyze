package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A message names a file from the directory that the place of the finding is
// shown from, also when the cache was filled from another one.
func TestMessagesNameFilesFromTheRunDirectory(t *testing.T) {
	module(t, map[string]string{
		"go.mod":       goMod,
		".golyze.yaml": "rules:\n  staticcheck/SA5005: error\n",
		"p/a.go":       "package p\n",
		"q/q.go":       "package q\n\nimport (\n\t\"fmt\"\n\t\"runtime\"\n)\n\n// F is.\nfunc F() {\n\tvar x *int\n\tfoo := func(*int) { fmt.Println(x) }\n\truntime.SetFinalizer(x, foo)\n}\n",
	})
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		dir  string
		args []string
		want []string
	}{
		{".", []string{"./..."}, []string{"(at q/q.go:11:9) ("}},
		{"p", []string{"./...", "../q"}, []string{"(at ../q/q.go:11:9) ("}},
		{".", []string{"--format", "json", "./..."}, []string{"(at q/q.go:11:9)\""}},
	} {
		t.Chdir(filepath.Join(root, tt.dir))
		for _, want := range tt.want {
			wantSameWithoutCache(t, tt.dir, want, tt.args...)
		}
	}

	// rule sample judges from the root of the module, and shows places from
	// the directory that it is run in.
	t.Chdir(filepath.Join(root, "p"))
	code, stdout, stderr := run("rule", "sample", "staticcheck/SA5005")
	if want := "(at ../q/q.go:11:9)"; code != 0 || !strings.Contains(stdout, want) {
		t.Errorf("rule sample: exit %d, want %q in:\n%s%s", code, want, stdout, stderr)
	}
}
