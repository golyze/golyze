package linters

import "testing"

func TestDocs(t *testing.T) {
	for _, l := range All() {
		for _, c := range l.Checks {
			if c.Doc == "" {
				t.Errorf("%s has no description: set Check.Doc, or add a revive rule to reviveDocs", c.ID())
			}
		}
	}
	for name := range reviveDocs {
		if findCheck(Get("revive"), name) == nil {
			t.Errorf("reviveDocs describes %q, which is no rule of revive", name)
		}
	}
}
