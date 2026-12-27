package lsp

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"slices"
	"strings"
)

// keep returns what to show in a file that golyze could not analyze: what the
// editor has, moved with the lines that are still there, and what the check
// found on other lines. The check runs only some rules there, so on a line that
// keeps a finding another rule would add one that golyze run does not show. Those
// about golyze's comments and configuration are all shown, as golyze run does.
func keep(was, now shown) []diagnostic {
	out := follow(was, now.base)
	kept := map[int]bool{}
	for _, d := range out {
		kept[d.Range.Start.Line] = true
	}
	for _, d := range now.diagnostics {
		same := func(o diagnostic) bool { o.offer = d.offer; return o == d }
		if !kept[d.Range.Start.Line] || strings.HasPrefix(d.Code, "golyze/") && !slices.ContainsFunc(out, same) {
			out = append(out, d)
		}
	}
	slices.SortStableFunc(out, func(a, b diagnostic) int {
		return cmp.Or(a.Range.Start.Line-b.Range.Start.Line, a.Range.Start.Character-b.Range.Start.Character)
	})
	return out
}

// follow returns the diagnostics of a text on the lines that they are about in
// another one, without those whose line was changed or removed. They are of an
// older text, so their fixes are not offered.
func follow(sh shown, text []byte) []diagnostic {
	to := sameLines(sh.base, text)
	out := []diagnostic{}
	for _, d := range sh.diagnostics {
		line := d.Range.Start.Line
		if line >= len(to) || to[line] < 0 {
			continue
		}
		d.Range.Start.Line, d.Range.End.Line = to[line], to[line]
		d.offer = Finding{}
		out = append(out, d)
	}
	return out
}

// movedTo returns what a check placed in a file, on the lines of the text that
// the document has now.
func movedTo(sh shown, doc document) shown {
	if sh.placed != nil {
		sh = *sh.placed
	}
	if !bytes.Equal(sh.base, doc.text) {
		placed := sh
		sh.diagnostics, sh.placed = follow(placed, doc.text), &placed
		sh.text, sh.base = sha256.Sum256(doc.text), doc.text
		sh.edited, sh.lines = nil, nil
	}
	sh.version = doc.version
	return sh
}

// followEdit follows the underlines of an editor from the text of the last edit
// to the next one. It reports whether one is left on a line of its own: its line
// was removed, and not just rewritten, which keeps the number of lines between
// those that stayed. That of the whole text can stay when a line moves. Among
// equal lines next to each other, any removed one can be the underlined one.
func followEdit(sh shown, text []byte) (lines []int, left bool) {
	before, at := sh.edited, sh.lines
	if before == nil {
		before = sh.base
		for _, d := range sh.diagnostics {
			at = append(at, d.Range.Start.Line)
		}
	}
	to := sameLines(before, text)
	old := bytes.Split(before, []byte("\n"))
	count := bytes.Count(text, []byte("\n")) + 1
	for _, line := range at {
		switch {
		case line >= len(to):
		case to[line] >= 0:
			left = left || removedBeside(old, to, line)
			line = to[line]
		default:
			first, end := line, line
			for first >= 0 && to[first] < 0 {
				first--
			}
			for end < len(to) && to[end] < 0 {
				end++
			}
			from, until := -1, count
			if first >= 0 {
				from = to[first]
			}
			if end < len(to) {
				until = to[end]
			}
			left = left || until-from != end-first
			line = from + line - first
		}
		lines = append(lines, line)
	}
	return lines, left
}

// removedBeside reports whether a line was removed from those equal to a line
// that are next to it.
func removedBeside(lines [][]byte, to []int, line int) bool {
	for _, step := range []int{-1, 1} {
		for i := line + step; i >= 0 && i < len(to) && bytes.Equal(lines[i], lines[line]); i += step {
			if to[i] < 0 {
				return true
			}
		}
	}
	return false
}

// moves reports whether a diagnostic of now is not among those of was.
func moves(was, now []diagnostic) bool {
	return slices.ContainsFunc(now, func(d diagnostic) bool {
		return !slices.ContainsFunc(was, func(o diagnostic) bool { o.offer = d.offer; return o == d })
	})
}

// sameLines returns, for each line of before, counted from 0, the line of after
// that it still is, or -1 when it was changed or removed. The lines that stay are
// a longest common subsequence: a diff with anchors, as internal/changed uses,
// can take lines between two edits for removed ones when they are not unique.
func sameLines(before, after []byte) []int {
	ids := map[string]int{}
	number := func(text []byte) []int {
		var out []int
		for line := range bytes.SplitSeq(bytes.TrimPrefix(text, byteOrderMark), []byte("\n")) {
			s := string(bytes.TrimSuffix(line, []byte("\r")))
			id, ok := ids[s]
			if !ok {
				id = len(ids)
				ids[s] = id
			}
			out = append(out, id)
		}
		return out
	}
	a, b := number(before), number(after)
	out := slices.Repeat([]int{-1}, len(a))
	pairLines(a, b, out)
	return out
}

// pairLines sets in out, for each line of a longest common subsequence of a and
// b, the number that the line of a has in b. It takes the time of the lines
// times those that differ, not the square of the lines from the first
// difference to the last, which an edit near each end of a long file would make.
func pairLines(a, b []int, out []int) {
	// The ends that both have are paired before any line is left out: after
	// that, an equal line further in could take the place of one at an end.
	start, n, m := 0, len(a), len(b)
	for start < n && start < m && a[start] == b[start] {
		out[start] = start
		start++
	}
	for n > start && m > start && a[n-1] == b[m-1] {
		n, m = n-1, m-1
		out[n] = m
	}
	a, b, out = a[start:n], b[start:m], out[start:n]
	// A line that only one of them has pairs with nothing. Without those, fixes
	// that write the same new lines, or a rewritten file, leave little to search.
	a, atA := sharedLines(a, b)
	b, atB := sharedLines(b, a)
	size := len(a) + len(b) + 3
	s := lineSearch{ahead: make([]int, size), back: make([]int, size), pair: func(i, j int) { out[atA[i]] = start + atB[j] }}
	s.pairs(a, b, 0, 0)
}

// sharedLines returns the lines of a that b has too, and their numbers in a.
func sharedLines(a, b []int) (lines, at []int) {
	has := make(map[int]bool, len(b))
	for _, line := range b {
		has[line] = true
	}
	for i, line := range a {
		if has[line] {
			lines, at = append(lines, line), append(at, i)
		}
	}
	return lines, at
}

// lineSearch is Myers's search for the shortest edit from one list of lines to
// another, from both ends, which needs no table of all pairs.
type lineSearch struct {
	// By diagonal, how many lines of a are behind the furthest point of the
	// search from the start, and from the end, or -1 when none is there.
	ahead, back []int
	pair        func(i, j int)
}

// pairs pairs the lines of a, which start at line i, with those of b, which
// start at line j.
func (s *lineSearch) pairs(a, b []int, i, j int) {
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		s.pair(i, j)
		a, b, i, j = a[1:], b[1:], i+1, j+1
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		s.pair(i+len(a)-1, j+len(b)-1)
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	if len(a) == 0 || len(b) == 0 {
		return
	}
	x, y := s.middle(a, b)
	s.pairs(a[:x], b[:y], i, j)
	s.pairs(a[x:], b[y:], i+x, j+y)
}

// middle returns a point halfway along a shortest edit from a to b: x lines of a
// and y lines of b are before it. Neither list may be empty, nor may they start
// or end with the same line, so that the point is at neither end.
func (s *lineSearch) middle(a, b []int) (x, y int) {
	n, m := len(a), len(b)
	// The diagonal k of a point is x-y, counted from either end.
	zero, delta := (n+m+1)/2+1, n-m
	for d := 0; ; d++ {
		for k := -d; k <= d; k += 2 {
			x := furthest(s.ahead, zero, k, d, n, m)
			for x >= 0 && x < n && x-k < m && a[x] == b[x-k] {
				x++
			}
			s.ahead[zero+k] = x
			// The other search is on this diagonal when delta is odd after d-1 steps.
			if o := delta - k; delta%2 != 0 && x >= 0 && -d < o && o < d && s.back[zero+o] >= 0 && x+s.back[zero+o] >= n {
				return x, x - k
			}
		}
		for k := -d; k <= d; k += 2 {
			x := furthest(s.back, zero, k, d, n, m)
			for x >= 0 && x < n && x-k < m && a[n-1-x] == b[m-1-(x-k)] {
				x++
			}
			s.back[zero+k] = x
			if o := delta - k; delta%2 == 0 && x >= 0 && -d <= o && o <= d && s.ahead[zero+o] >= 0 && x+s.ahead[zero+o] >= n {
				return n - x, m - (x - k)
			}
		}
	}
}

// furthest returns where a search gets on the diagonal k with its d-th removed
// or added line, from where it was on the diagonals beside it, or -1.
func furthest(v []int, zero, k, d, n, m int) int {
	if d == 0 {
		return 0
	}
	x := -1
	if k < d {
		if above := v[zero+k+1]; above >= 0 && above-k <= m {
			x = above
		}
	}
	if k > -d {
		if left := v[zero+k-1]; left >= 0 && left < n && left+1 > x {
			x = left + 1
		}
	}
	return x
}
