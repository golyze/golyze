package outcomes

import (
	"testing"
	"time"
)

func TestReadLeavesOutExpiredFindings(t *testing.T) {
	m, err := In(t.TempDir(), "example.com/m")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	err = m.Update("checkout", func(_ []Open, c *Changes) []Open {
		c.Add("errcheck/unchecked-error")
		return []Open{{Entry: "a", Seen: Day(now)}, {Entry: "b", Seen: Day(now.Add(-2 * maxAge))}}
	})
	if err != nil {
		t.Fatal(err)
	}
	totals, open, err := m.Read(now)
	if err != nil || len(open) != 1 || open[0].Entry != "a" || totals["errcheck/unchecked-error"].New != 1 {
		t.Errorf("Read = %v, %+v, %v", totals, open, err)
	}
}
