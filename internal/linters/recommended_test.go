package linters

import "testing"

// An entry for a rule that does not exist would leave it out without notice.
func TestRecommendedRulesExist(t *testing.T) {
	for id := range recommended {
		c, err := Lookup(id)
		if err != nil {
			t.Error(err)
		} else if c.AlwaysOn {
			t.Errorf("%s is always on, and in no preset", id)
		}
	}
}
