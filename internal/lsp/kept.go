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
	}
	sh.version = doc.version
	return sh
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
		// An editor leaves out the byte order mark that the disk has.
		for line := range bytes.SplitSeq(bytes.TrimPrefix(text, []byte("\ufeff")), []byte("\n")) {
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
	pairLines(a, b, 0, 0, out)
	return out
}

// pairLines pairs the lines of a, which start at line i, with those of b, which
// start at line j, by Hirschberg's algorithm, which needs no table of all pairs.
func pairLines(a, b []int, i, j int, out []int) {
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		out[i] = j
		a, b, i, j = a[1:], b[1:], i+1, j+1
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		out[i+len(a)-1] = j + len(b) - 1
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	switch {
	case len(a) == 0 || len(b) == 0:
	case len(a) == 1:
		if k := slices.Index(b, a[0]); k >= 0 {
			out[i] = j + k
		}
	default:
		half := len(a) / 2
		head, tail := common(a[:half], b, false), common(a[half:], b, true)
		at := 0
		for k := range head {
			if head[k]+tail[k] > head[at]+tail[at] {
				at = k
			}
		}
		pairLines(a[:half], b[:at], i, j, out)
		pairLines(a[half:], b[at:], i+half, j+at, out)
	}
}

// common returns, for each k, how many lines a has in common with b[:k], in the
// same order, or with b[k:] from the end.
func common(a, b []int, fromEnd bool) []int {
	n := len(b)
	row := make([]int, n+1)
	for x := range a {
		line := a[x]
		if fromEnd {
			line = a[len(a)-1-x]
		}
		diagonal := 0
		for k := 1; k <= n; k++ {
			other := b[k-1]
			if fromEnd {
				other = b[n-k]
			}
			above := row[k]
			if line == other {
				row[k] = diagonal + 1
			} else {
				row[k] = max(above, row[k-1])
			}
			diagonal = above
		}
	}
	if fromEnd {
		slices.Reverse(row)
	}
	return row
}
