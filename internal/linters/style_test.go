package linters

import (
	"slices"
	"strings"
	"testing"
)

// golyze rule demote approves the lower level of these by itself, so a rule about
// correctness or security has no place among them.
func TestStyleRules(t *testing.T) {
	listed := func(id string) bool {
		linter, check, _ := strings.Cut(id, "/")
		return slices.Contains(styleRules[linter], check)
	}
	for linter, checks := range styleRules {
		for i, check := range checks {
			id := linter + "/" + check
			if c, err := Lookup(id); err != nil || !c.Style {
				t.Errorf("%s is listed, but no rule is marked: %v", id, err)
			}
			if slices.Contains(checks[:i], check) {
				t.Errorf("%s is listed twice", id)
			}
		}
	}
	for _, l := range All() {
		for _, c := range l.Checks {
			id := c.ID()
			if c.Style != listed(id) {
				t.Errorf("%s: marked %v, listed %v", id, c.Style, listed(id))
			}
			never := false
			switch l.Name {
			case "govet", "golyze", "modernize":
				never = true
			case "staticcheck":
				never = strings.HasPrefix(c.Name, "SA") || strings.HasPrefix(c.Name, "QF")
			}
			if c.Style && never {
				t.Errorf("%s is marked", id)
			}
		}
	}
	// Each can point at a bug.
	for _, id := range []string{"staticcheck/S1040", "staticcheck/ST1018"} {
		if c, err := Lookup(id); err != nil || c.Style {
			t.Errorf("%s: marked, or %v", id, err)
		}
	}
}
