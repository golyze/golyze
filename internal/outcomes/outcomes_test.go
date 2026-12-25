package outcomes

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestFind(t *testing.T) {
	const before = "func F() {\n\ta()\n\tx()\n\tb()\n\n\tif c {\n\t\tx()\n\t}\n}"
	for name, tc := range map[string]struct {
		line    int // of the finding in before
		now     string
		want    int
		instead []int
	}{
		"nothing changed":        {3, before, 3, nil},
		"a line above":           {3, "func F() {\n\tz()\n\ta()\n\tx()\n\tb()\n}", 4, nil},
		"in another block":       {3, "func F() {\n\ta()\n\tif z {\n\t\tx()\n\t}\n\tb()\n}", 4, nil},
		"removed, not the other": {3, "func F() {\n\ta()\n\tb()\n\n\tif c {\n\t\tx()\n\t}\n}", 0, nil},
		"changed, not the other": {3, "func F() {\n\ta()\n\ty()\n\tb()\n\n\tif c {\n\t\tx()\n\t}\n}", 0, []int{3}},
		"changed to several":     {3, "func F() {\n\ta()\n\tif x() {\n\t\treturn\n\t}\n\tb()\n}", 0, []int{3, 4, 5}},
		"the second removed":     {7, "func F() {\n\ta()\n\tx()\n\tb()\n\n\tif c {\n\t}\n}", 0, nil},
		"everything changed":     {3, "func F() { y() }", 0, []int{1}},
		"the declaration's line": {1, "func F(z int) {\n\ta()\n\tx()\n\tb()\n}", 0, []int{1}},
	} {
		var o Open
		if !NewText([]byte(before)).Place(&o, tc.line) {
			t.Fatal(name)
		}
		// Between others, which can have the same lines.
		now := NewText([]byte("package p\n\nfunc E() {\n\tx()\n}\n\n" + tc.now + "\n\nfunc G() {\n\tx()\n}\n"))
		const above = 6
		line, instead := now.Find(o, above+1, above+1+strings.Count(tc.now, "\n"))
		if line > 0 {
			line -= above
		}
		for i := range instead {
			instead[i] -= above
		}
		if line != tc.want || !reflect.DeepEqual(instead, tc.instead) {
			t.Errorf("%s: line %d, instead %v; want %d, %v", name, line, instead, tc.want, tc.instead)
		}
	}
}

func TestInRejectsPathsOutside(t *testing.T) {
	for _, path := range []string{"", "..", "../x", "a/../../x", "/etc", "a//b"} {
		if m, err := In("state", path); err == nil {
			t.Errorf("%q is in %s", path, m.dir)
		}
	}
	if m, err := In("state", "shop"); err != nil || m.dir != filepath.Join("state", "shop") {
		t.Errorf("%v, %v", m, err)
	}
}

func TestUpdateAtTheSameTime(t *testing.T) {
	m, err := In(t.TempDir(), "example.com/m")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			err := m.Update([]string{"a", "b"}[i%2], func(open []Open, c *Changes) []Open {
				c.Add("l/r")
				return append(open, Open{Runs: 1})
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for _, checkout := range []string{"a", "b"} {
		if err := m.Update(checkout, func(open []Open, c *Changes) []Open {
			if len(open) != 10 || c.totals["l/r"].New != 20 {
				t.Errorf("%s: %d open, %+v", checkout, len(open), c.totals["l/r"])
			}
			return nil
		}); err != nil {
			t.Error(err)
		}
		if m.HasOpen(checkout) {
			t.Error("a file without open findings is left")
		}
	}
}

func TestUpdateLeavesWhatItCannotRead(t *testing.T) {
	m, err := In(t.TempDir(), "example.com/m")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(m.dir, totalsFile)
	if err := os.WriteFile(name, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = m.Update("a", func([]Open, *Changes) []Open {
		t.Error("it goes on")
		return nil
	})
	if data, _ := os.ReadFile(name); err == nil || string(data) != "{" {
		t.Errorf("%v, %q", err, data)
	}
}

// Either both files change or none does.
func TestUpdateThatCannotWriteAFile(t *testing.T) {
	for _, broken := range []string{"totals", "open"} {
		t.Run(broken, func(t *testing.T) {
			m, err := In(t.TempDir(), "example.com/m")
			if err != nil {
				t.Fatal(err)
			}
			names := map[string]string{"totals": filepath.Join(m.dir, totalsFile), "open": m.open("a")}
			err = m.Update("a", func(open []Open, c *Changes) []Open {
				if err := os.Mkdir(names[broken], 0o700); err != nil {
					t.Fatal(err)
				}
				c.Add("l/r")
				return append(open, Open{Runs: 1})
			})
			if err == nil {
				t.Error("no error")
			}
			if broken == "open" {
				// The next update counts again, from what was there before.
				if err := os.Remove(names[broken]); err != nil {
					t.Fatal(err)
				}
				if err := m.Update("a", func(open []Open, c *Changes) []Open {
					if len(open) != 0 || len(c.totals) != 0 {
						t.Errorf("%v, %v", open, c.totals)
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				return
			}
			delete(names, broken)
			for _, name := range names {
				if _, err := os.Lstat(name); err == nil {
					t.Errorf("%s was written", name)
				}
			}
		})
	}
}

func TestOldFindingsOfOtherCheckouts(t *testing.T) {
	m, err := In(t.TempDir(), "example.com/m")
	if err != nil {
		t.Fatal(err)
	}
	add := func(open []Open, _ *Changes) []Open { return append(open, Open{Entry: "e", Runs: 1}) }
	for _, checkout := range []string{"deleted", "recent"} {
		if err := m.Update(checkout, add); err != nil {
			t.Fatal(err)
		}
	}
	for checkout, days := range map[string]int{"deleted": 32, "recent": 29} {
		at := time.Now().AddDate(0, 0, -days)
		if err := os.Chtimes(m.open(checkout), at, at); err != nil {
			t.Fatal(err)
		}
	}
	// golyze did not write these.
	others := []string{"open-api.json", "open-0123abcd.json"}
	for _, name := range others {
		name, at := filepath.Join(m.dir, name), time.Now().AddDate(-1, 0, 0)
		if err := os.WriteFile(name, []byte(`{"openapi":"3.1.0"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(name, at, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Update("own", add); err != nil {
		t.Fatal(err)
	}
	if m.HasOpen("deleted") || !m.HasOpen("recent") || !m.HasOpen("own") {
		t.Error("only the open findings that no run has found for 30 days go")
	}
	for _, name := range others {
		if _, err := os.Stat(filepath.Join(m.dir, name)); err != nil {
			t.Error(err)
		}
	}
}

func TestExpired(t *testing.T) {
	now := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)
	for seen, want := range map[string]bool{"2026-12-24": false, "2026-11-24": false, "2026-11-22": true, "": true} {
		if got := (Open{Seen: seen}).Expired(now); got != want {
			t.Errorf("%q: %t", seen, got)
		}
	}
}
