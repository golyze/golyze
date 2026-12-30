package cache

import (
	"bytes"
	"os"
	"slices"
	"testing"
)

func TestDamagedEntry(t *testing.T) {
	data := []byte("some result")
	damages := map[string]func(entry []byte) []byte{
		"cut short":   func(b []byte) []byte { return b[:len(b)-1] },
		"cut to less": func(b []byte) []byte { return b[:2] },
		"emptied":     func([]byte) []byte { return nil },
		"zeroed":      func(b []byte) []byte { return make([]byte, len(b)) },
		"longer":      func(b []byte) []byte { return append(b, 0) },
		"overwritten": func(b []byte) []byte { return bytes.Repeat([]byte{0xa5}, len(b)) },
		"not sealed":  func([]byte) []byte { return data },
	}
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range kinds {
		t.Run(kind.name, func(t *testing.T) {
			k := key(kind.name)
			if err := s.Put(kind, k, data); err != nil {
				t.Fatal(err)
			}
			whole, err := os.ReadFile(s.path(kind, k))
			if err != nil {
				t.Fatal(err)
			}
			missing := func(what string, entry []byte) {
				t.Helper()
				if err := os.WriteFile(s.path(kind, k), entry, 0o644); err != nil {
					t.Fatal(err)
				}
				if b, ok := s.Get(kind, k); ok {
					t.Errorf("%s: read %q", what, b)
				}
			}
			for name, damage := range damages {
				missing(name, damage(slices.Clone(whole)))
			}
			for bit := range 8 * len(whole) {
				b := slices.Clone(whole)
				b[bit/8] ^= 1 << (bit % 8)
				missing("a flipped bit", b)
			}
			if err := s.Put(kind, k, data); err != nil {
				t.Fatal(err)
			}
			if b, ok := s.Get(kind, k); !ok || !bytes.Equal(b, data) {
				t.Errorf("stored again, read %q, %v", b, ok)
			}
		})
	}
}

func TestSealBeside(t *testing.T) {
	sealed := Seal([]byte("a"), []byte("b"), []byte("c"))
	if b, ok := Unseal(sealed, []byte("b"), []byte("c")); !ok || string(b) != "a" {
		t.Errorf("%q, %v", b, ok)
	}
	for _, beside := range [][][]byte{nil, {[]byte("b")}, {[]byte("b"), []byte("d")}, {[]byte("c"), []byte("b")}} {
		if _, ok := Unseal(sealed, beside...); ok {
			t.Errorf("with %q beside", beside)
		}
	}
}
