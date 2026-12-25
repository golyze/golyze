package linters

import (
	"go/version"
	"slices"
	"testing"
)

func TestNeedsGo(t *testing.T) {
	for id, needs := range needsGo {
		if _, err := Lookup(id); err != nil || !version.IsValid("go"+needs) {
			t.Errorf("%s: %q, %v", id, needs, err)
		}
	}
	// Whoever adds a rule about a newer Go has to look at what it needs.
	for _, l := range All() {
		for _, c := range l.Checks {
			if l.Name == "modernize" && c.NeedsGo() == "" && !slices.Contains([]string{"importcomment", "stringsbuilder"}, c.Name) {
				t.Errorf("%s: which Go does it need?", c.ID())
			}
		}
	}
}
