package cachetest

import (
	"slices"
	"testing"
)

func TestDiff(t *testing.T) {
	for _, tc := range []struct {
		name          string
		cached, fresh []string
		differ        bool
	}{
		{"same", []string{"a", "b"}, []string{"a", "b"}, false},
		{"lost", []string{"a"}, []string{"a", "b"}, true},
		{"kept", []string{"a", "b"}, []string{"a"}, true},
		{"twice", []string{"a", "a"}, []string{"a"}, true},
		{"another order", []string{"b", "a"}, []string{"a", "b"}, true},
		{"no result in both", []string{noResult + "x"}, []string{noResult + "x"}, true},
	} {
		if diff := (Runs{Cached: tc.cached, Fresh: tc.fresh}).Diff(); (diff != "") != tc.differ {
			t.Errorf("%s: %q", tc.name, diff)
		}
	}
}

// golyze cuts a long stack trace, so no empty line ends it.
func TestLinesWithoutStackTrace(t *testing.T) {
	got := linesOf("a.go:1:1: found\n", "golyze: r: panic: x\n  goroutine 7 [running]:\n  main.f(0x1)\n  \t/a.go:1 +0x\ngolyze: other\n")
	want := []string{"a.go:1:1: found", "golyze: other", "golyze: r: panic: x"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestUntimed(t *testing.T) {
	const kept = "golyze: at main: r: panic: x\nthis run took out findings\na.go:1:1: finishing after 10s\n"
	const slow = "golyze: at main: 3 of 4 packages done after 10s, dependencies included\ngolyze: finishing after 10s\ngolyze: local/r has been running on example.com/m [example.com/m.test] for 10s\n"
	if got := Untimed(slow + kept + slow); got != kept {
		t.Errorf("got %q, want %q", got, kept)
	}
}
