package baseline

import "testing"

// Entries that differ must not compare as equal: what is sorted by Compare would depend
// on the order of a map.
func TestCompareTellsEntriesApart(t *testing.T) {
	base := Entry{Dir: "a", Decl: "F", File: "f.go", Rule: "r"}
	for name, other := range map[string]Entry{
		"dir":  {Dir: "b", Decl: "F", File: "f.go", Rule: "r"},
		"test": {Dir: "a", Test: true, Decl: "F", File: "f.go", Rule: "r"},
		"decl": {Dir: "a", Decl: "G", File: "f.go", Rule: "r"},
		"file": {Dir: "a", Decl: "F", File: "g.go", Rule: "r"},
		"rule": {Dir: "a", Decl: "F", File: "f.go", Rule: "s"},
	} {
		if base.Compare(other) >= 0 || other.Compare(base) <= 0 {
			t.Errorf("%s: %+v is not before %+v", name, base, other)
		}
	}
	if base.Compare(base) != 0 {
		t.Error("an entry differs from itself")
	}
}
