package engine

import (
	"reflect"
	"testing"

	"github.com/golyze/golyze/internal/cache"
)

// TestEntryKeepsEveryField fails for a field that encode or decode leaves out.
func TestEntryKeepsEveryField(t *testing.T) {
	var full pkgEntry
	fillExported(t, reflect.ValueOf(&full).Elem())
	key := cache.NewHasher("x").Sum()
	for name, want := range map[string]pkgEntry{
		"full":  full,
		"empty": {},
		"plain": {Deps: []depRef{{ID: "a", API: key}, {ID: "b [b.test]", FactsDigest: key}}, Surface: surface{API: key}, Facts: factSet{Encoded: []byte("facts")}},
	} {
		data, err := want.encode()
		if err != nil {
			t.Fatal(err)
		}
		var got pkgEntry
		if err := got.decode(data); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, %v\nwant %+v", name, got, err, want)
		}
		for i := range data {
			if err := new(pkgEntry).decode(data[:i]); err == nil {
				t.Errorf("%s: no error for the first %d bytes of %d", name, i, len(data))
			}
		}
		if err := new(pkgEntry).decode(append(data, 0)); err == nil {
			t.Errorf("%s: no error for a byte too many", name)
		}
	}
}
