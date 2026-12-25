package changed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTreeSharesReplacesInGoWork(t *testing.T) {
	const comment = "\n// golyze: the modules replace these with the same directories.\n"
	for _, tc := range []struct {
		name string
		// What the go.mod files of ., a/b and c replace x.example/x with, with
		// ROOT for the top of the repository, and what go.work does.
		top, deep, last, work string
		want                  string // that the tree's go.work gets
	}{
		{name: "one version", top: "v1.0.0 => ROOT/x", deep: "v1.0.0 => ROOT/x", want: "replace x.example/x v1.0.0 => ./x\n"},
		{name: "outside the repository", top: "v1.0.0 => ROOT/../x", deep: "v1.0.0 => ROOT/../x", want: "replace x.example/x v1.0.0 => ../x\n"},
		// go resolves these before it compares them.
		{name: "every version", top: "=> ROOT/x", deep: "=> ROOT/x"},
		{name: "a version and every version", top: "=> ROOT/x", deep: "v1.0.0 => ROOT/x", want: "replace x.example/x v1.0.0 => ./x\n"},
		// go uses the last one here, and reports nothing.
		{name: "every version at last", top: "v1.0.0 => ROOT/x", deep: "v1.0.0 => ROOT/x", last: "=> ROOT/y", want: "replace x.example/x v1.0.0 => ./y\n"},
		{name: "different directories", top: "v1.0.0 => ROOT/x", deep: "v1.0.0 => ROOT/y"},
		{name: "another version", top: "v1.0.0 => ROOT/x", deep: "v1.1.0 => ROOT/x"},
		{name: "in go.work", top: "v1.0.0 => ROOT/x", deep: "v1.0.0 => ROOT/x", work: "v1.0.0 => ./y"},
		{name: "in go.work and every version", top: "=> ROOT/x", deep: "v1.0.0 => ROOT/x", work: "v1.0.0 => ./x"},
		{name: "every version in go.work", top: "v1.0.0 => ROOT/x", deep: "v1.0.0 => ROOT/x", work: "=> ./y"},
		{name: "another version in go.work", top: "v1.0.0 => ROOT/x", deep: "v1.0.0 => ROOT/x", work: "v1.1.0 => ./y", want: "replace x.example/x v1.0.0 => ./x\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepo(t, map[string]string{"a.go": "package m\n"})
			replace := func(what string) string {
				if what == "" {
					return ""
				}
				return "\nreplace x.example/x " + strings.ReplaceAll(what, "ROOT", filepath.ToSlash(r.Root)) + "\n"
			}
			work := "go 1.27\n\nuse (\n\t.\n\t./a/b\n\t./c\n)\n" + replace(tc.work)
			r.write(map[string]string{
				"go.work": work, "go.mod": "module m\n" + replace(tc.top), "a/b/go.mod": "module b\n" + replace(tc.deep), "c/go.mod": "module c\n" + replace(tc.last),
			})
			r.commit()
			r.ref = r.reference("HEAD")
			want := work
			if tc.want != "" {
				want += comment + tc.want
			}
			cacheDir := t.TempDir()
			for range 2 {
				tree := r.before(cacheDir)
				if got, err := os.ReadFile(filepath.Join(tree.Path(r.Root), "go.work")); err != nil || string(got) != want {
					t.Errorf("go.work is %v\n%swant\n%s", err, got, want)
				}
				tree.Close()
			}
			if got, err := os.ReadFile(filepath.Join(r.Root, "go.work")); err != nil || string(got) != work {
				t.Errorf("the user's go.work is now %v\n%s", err, got)
			}
		})
	}
}

func TestLowest(t *testing.T) {
	for name, want := range map[string]string{"x.example/x": "v0.0.0", "x.example/x/v2": "v2.0.0", "gopkg.in/x.v1": "v1.0.0"} {
		if got := lowest(name); got != want {
			t.Errorf("lowest(%q) = %s, want %s", name, got, want)
		}
	}
}
