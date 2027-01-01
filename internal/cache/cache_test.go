package cache

import "testing"

// Two keys that are the same by mistake give a run the findings of other code.
func TestKeysDiffer(t *testing.T) {
	type add func(*Hasher) *Hasher
	str := func(s string) add { return func(h *Hasher) *Hasher { return h.String(s) } }
	bytes := func(s string) add { return func(h *Hasher) *Hasher { return h.Bytes([]byte(s)) } }
	number := func(n int64) add { return func(h *Hasher) *Hasher { return h.Int(n) } }
	other := func(s string) add { return func(h *Hasher) *Hasher { return h.Key(key(s)) } }
	for name, two := range map[string][2][]add{
		"strings":           {{str("a")}, {str("b")}},
		"bytes":             {{bytes("a")}, {bytes("b")}},
		"numbers":           {{number(1)}, {number(2)}},
		"keys":              {{other("a")}, {other("b")}},
		"strings cut apart": {{str("ab"), str("c")}, {str("a"), str("bc")}},
		"bytes cut apart":   {{bytes("ab"), bytes("c")}, {bytes("a"), bytes("bc")}},
	} {
		sum := func(kind string, adds []add) Key {
			h := NewHasher(kind)
			for _, a := range adds {
				a(h)
			}
			return h.Sum()
		}
		if sum("k", two[0]) == sum("k", two[1]) {
			t.Errorf("%s: the same key", name)
		}
		if sum("k", two[0]) == sum("l", two[0]) {
			t.Errorf("%s: the same key for two kinds", name)
		}
	}
}
