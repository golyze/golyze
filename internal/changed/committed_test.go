package changed

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitted(t *testing.T) {
	r := newRepo(t, map[string]string{"m/a/x": "1\n2\n", "m/a/empty": "", "m/a/below/y": "3", "n/a/z": "4", "a/other": "5"})
	if err := os.Symlink("x", filepath.Join(r.Root, "m/a/link")); err != nil {
		t.Fatal(err)
	}
	r.commit()
	r.write(map[string]string{"m/a/x": "changed", "m/a/new": "6"})
	r.run("add", "-A")
	inA := func(file string) bool {
		return filepath.Base(filepath.Dir(file)) == "a" && filepath.Base(file) != "other"
	}
	for range 2 {
		top, files, err := Committed(filepath.Join(r.Root, "m"), inA)
		got := map[string]string{}
		for file, data := range files {
			got[filepath.ToSlash(strings.TrimPrefix(file, top))] = string(data)
		}
		if got, want := fmt.Sprintf("%q %v", got, err), `map["/m/a/empty":"" "/m/a/x":"1\n2\n" "/n/a/z":"4"] <nil>`; got != want {
			t.Errorf("%s, want %s", got, want)
		}
		if err := os.RemoveAll(filepath.Join(r.Root, "m/a")); err != nil {
			t.Fatal(err)
		}
	}
	if _, files, err := Committed(r.Root, func(string) bool { return false }); len(files) > 0 || err != nil {
		t.Errorf("none is wanted: %q, %v", files, err)
	}
}
