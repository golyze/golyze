package changed

import (
	"path/filepath"
	"testing"
)

func TestFromOther(t *testing.T) {
	join := func(names ...string) string { return string(filepath.Separator) + filepath.Join(names...) }
	here, there := &Tree{root: join("c", "a", "root")}, &Tree{root: join("c", "b", "root")}
	for name, want := range map[string]string{
		join("c", "b", "root", "w", "a.go"):  join("c", "a", "root", "w", "a.go"),
		join("c", "b", "rootx", "w", "a.go"): join("c", "b", "rootx", "w", "a.go"),
		"in " + join("c", "b", "root", "w"):  "in " + join("c", "b", "root", "w"),
	} {
		if got := here.FromOther(there, name); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}
