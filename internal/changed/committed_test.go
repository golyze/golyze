package changed

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestCommitted(t *testing.T) {
	r := newRepo(t, map[string]string{"m/a/x": "1\n2\n", "m/a/empty": "", "m/a/below/y": "3", "m/ab/z": "4"})
	if err := os.Symlink("x", filepath.Join(r.Root, "m/a/link")); err != nil {
		t.Fatal(err)
	}
	r.commit()
	r.write(map[string]string{"m/a/x": "changed", "m/a/new": "5"})
	r.run("add", "-A")
	module := filepath.Join(r.Root, "m")
	want := `map["empty":"" "x":"1\n2\n"] <nil>`
	for range 2 {
		files, err := Committed(module, filepath.Join(module, "a"))
		if got := fmt.Sprintf("%q %v", files, err); got != want {
			t.Errorf("%s, want %s", got, want)
		}
		if err := os.RemoveAll(filepath.Join(module, "a")); err != nil {
			t.Fatal(err)
		}
	}
	if files, err := Committed(module, filepath.Join(module, "none")); len(files) > 0 || err != nil {
		t.Errorf("a directory that is not there: %q, %v", files, err)
	}
}
