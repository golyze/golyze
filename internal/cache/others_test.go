package cache

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A name that golyze gives to something in the cache and that OthersKey does not
// know makes each run with the cache in the module one after a change.
func TestOthersKey(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	empty := OthersKey(dir)
	for _, k := range kinds {
		if err := s.Put(k, key(k.name), []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range dirKinds {
		entry := putDir(t, k, dir, strings.Repeat("a", k.digits))
		if err := MakeDir(filepath.Join(k.In(dir), strings.Repeat("b", k.digits))); err != nil {
			t.Fatal(err)
		}
		tmp, held, err := MkdirHeld(k.In(dir))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = held.Close() }()
		if err := Replace(tmp, entry); err != nil {
			t.Fatal(err)
		}
	}
	Trim(dir, 0)
	if OthersKey(dir) != empty {
		t.Error("the key covers what golyze stored")
	}
	seen := map[Key]string{empty: "nothing"}
	for _, name := range []string{"a.go", "tool/a.go", "pkg/a.go", "pkg/tool/a.go", "worker/a.go", "worker/tool/a.go"} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		k := OthersKey(dir)
		if other, ok := seen[k]; ok {
			t.Errorf("the key with %s is that with %s", name, other)
		}
		seen[k] = name
	}
}
