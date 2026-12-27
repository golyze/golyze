package lsp

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

// The lines that stay are compared with a table of all pairs, which is too slow
// for the server but simple to get right.
func TestPairLinesIsLongest(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for range 20000 {
		kinds := 1 + random.IntN(8)
		lines := func() []int {
			out := make([]int, random.IntN(30))
			for i := range out {
				out[i] = random.IntN(kinds)
			}
			return out
		}
		a, b := lines(), lines()
		longest := make([]int, len(b)+1)
		for _, x := range a {
			diagonal := 0
			for k, y := range b {
				above := longest[k+1]
				if x == y {
					longest[k+1] = diagonal + 1
				} else {
					longest[k+1] = max(above, longest[k])
				}
				diagonal = above
			}
		}
		to := slices.Repeat([]int{-1}, len(a))
		pairLines(a, b, to)
		paired, last := 0, -1
		for i, j := range to {
			if j < 0 {
				continue
			}
			if j <= last || j >= len(b) || a[i] != b[j] {
				t.Fatalf("%v and %v: %v", a, b, to)
			}
			paired, last = paired+1, j
		}
		if paired != longest[len(b)] {
			t.Fatalf("%v and %v: %d lines paired, of %d", a, b, paired, longest[len(b)])
		}
	}
}

// Edits at both ends of a long file, as of a comment at the top and one at the
// bottom, must not take the square of its length, which is minutes here.
func TestPairLinesOfDistantEdits(t *testing.T) {
	a := make([]int, 200_000)
	for i := range a {
		a[i] = i % 1000
	}
	// The added line and the removed one are elsewhere in both too, so that
	// the comparison cannot leave them out.
	b := slices.Concat(a[:1], []int{a[5]}, a[1:len(a)-2], a[len(a)-1:])
	to := slices.Repeat([]int{-1}, len(a))
	start := time.Now()
	pairLines(a, b, to)
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("took %s", took)
	}
	if got := []int{to[1], to[len(a)-2], to[len(a)-1]}; !slices.Equal(got, []int{2, -1, len(a) - 1}) {
		t.Errorf("line 1 and the last two are at %v", got)
	}
}

// Of two equal lines of which the first is rewritten, the second stays, so that
// its finding does not move to the rewritten one.
func TestSameLinesBesideARewrittenLine(t *testing.T) {
	for _, tc := range []struct{ before, after string }{{"p\nx\nx\nr", "p\ny\nx\nr"}, {"p\ny\nx\nr", "p\nx\nx\nr"}} {
		if got, want := sameLines([]byte(tc.before), []byte(tc.after)), []int{0, -1, 2, 3}; !slices.Equal(got, want) {
			t.Errorf("%q to %q: got %v, want %v", tc.before, tc.after, got, want)
		}
	}
}
