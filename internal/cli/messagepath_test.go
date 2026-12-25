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
		"go.mod":      goMod,
		"golyze.yaml": "rules:\n  revive/confusing-naming: error\n  staticcheck/SA5005: error\n  goconst/repeated-string: { level: error, options: { find-duplicates: true } }\n",
		"p/a.go":      "package p\n\n// Rename is.\nfunc Rename() {}\n\nconst first = \"a longer string value\"\n",
		"p/b.go":      "package p\n\nconst second = \"a longer string value\"\n\nfunc rename() {}\n",
		"q/q.go":      "package q\n\nimport (\n\t\"fmt\"\n\t\"runtime\"\n)\n\n// F is.\nfunc F() {\n\tvar x *int\n\tfoo := func(*int) { fmt.Println(x) }\n\truntime.SetFinalizer(x, foo)\n}\n",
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
		{".", []string{"./..."}, []string{"duplicate of `first` at p/a.go:6:7 (", "function 'Rename' in p/a.go (", "(at q/q.go:11:9) ("}},
		{"p", []string{"./...", "../q"}, []string{"duplicate of `first` at a.go:6:7 (", "function 'Rename' in a.go (", "(at ../q/q.go:11:9) ("}},
		{".", []string{"--format", "json", "./..."}, []string{"duplicate of `first` at p/a.go:6:7\"", "function 'Rename' in p/a.go\"", "(at q/q.go:11:9)\""}},
	} {
		t.Chdir(filepath.Join(root, tt.dir))
		for _, want := range tt.want {
			wantSameWithoutCache(t, tt.dir, want, tt.args...)
		}
	}

	// rule sample judges from the root of the module, and shows places from
	// the directory that it is run in.
	t.Chdir(filepath.Join(root, "p"))
	code, stdout, stderr := run("rule", "sample", "revive/confusing-naming")
	if want := "function 'Rename' in a.go"; code != 0 || !strings.Contains(stdout, want) {
		t.Errorf("rule sample: exit %d, want %q in:\n%s%s", code, want, stdout, stderr)
	}
}
