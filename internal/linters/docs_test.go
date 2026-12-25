package linters

import "testing"

func TestDocs(t *testing.T) {
	for _, l := range All() {
		for _, c := range l.Checks {
			if c.Doc == "" {
				t.Errorf("%s has no description: set Check.Doc", c.ID())
			}
		}
	}
}
