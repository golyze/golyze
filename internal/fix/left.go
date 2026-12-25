package fix

import (
	"bytes"
	"slices"
	"sort"
	"strings"

	"github.com/golyze/golyze/internal/report"
)

// Left reports, by pass and fix, which fixes the text after the last of the
// passes has. It leaves out those that led in a circle: a fix that a later one
// undid, and the one that undid it. The passes follow each other: each changes
// the text that the one before left.
func Left(passes []*Pass) [][]bool {
	left, circled := make([][]bool, len(passes)), make([][]bool, len(passes))
	files := map[string]int{}
	for i, p := range passes {
		left[i], circled[i] = make([]bool, len(p.Made)), make([]bool, len(p.Made))
		for _, f := range p.Files {
			files[f.Name]++
		}
	}
	for name, n := range files {
		if n == 1 {
			continue // no other pass changed it
		}
		h, at := historyOf(name, passes)
		for i, p := range passes {
			for j, made := range p.Made {
				for _, e := range made {
					if e.File == name && at[i] >= 0 {
						stays, known := h.stays(at[i], e)
						left[i][j] = left[i][j] || known && stays
						circled[i][j] = circled[i][j] || known && !stays
					}
				}
			}
		}
	}
	for i := range left {
		for j := range left[i] {
			left[i][j] = left[i][j] || !circled[i][j]
		}
	}
	return left
}

// history is one file in the passes that changed it.
type history []step

type step struct {
	before, after solid
	// there leads from before to after, and back the other way. Each has one
	// stage for the edits, and one for what gofmt and the repair of the imports
	// did after them.
	there, back [2][]swap
}

// swap replaces solid bytes, and added is how many come in their place.
type swap struct{ from, to, added int }

// place is the solid bytes from one to another, or what is before one.
type place struct{ from, to int }

// historyOf returns the history of a file, and which step of it each pass is,
// or -1.
func historyOf(name string, passes []*Pass) (h history, at []int) {
	for _, p := range passes {
		i := slices.IndexFunc(p.Files, func(f File) bool { return f.Name == name })
		if i < 0 {
			at = append(at, -1)
			continue
		}
		at = append(at, len(h))
		f, edits := p.Files[i], p.taken[name]
		s := step{after: newSolid(f.After)}
		if len(h) > 0 {
			s.before = h[len(h)-1].after
		} else {
			s.before = newSolid(f.Before)
		}
		for _, e := range edits {
			e = trimmed(f.Before, e)
			s.there[0] = append(s.there[0], swap{s.before.count(e.Start), s.before.count(e.End), len(newSolid([]byte(e.Text)).at)})
		}
		s.there[1] = tidied(newSolid(edits.apply(f.Before)), s.after)
		s.back = [2][]swap{reversed(s.there[1]), reversed(s.there[0])}
		h = append(h, s)
	}
	return h, at
}

// tidied returns what differs in more than the layout, which are the import
// declarations at most, as one swap.
func tidied(a, b solid) []swap {
	n := min(len(a.at), len(b.at))
	head, tail := 0, 0
	for head < n && a.byte(head) == b.byte(head) {
		head++
	}
	for tail < n-head && a.byte(len(a.at)-1-tail) == b.byte(len(b.at)-1-tail) {
		tail++
	}
	if head == len(a.at) && head == len(b.at) {
		return nil
	}
	return []swap{{head, len(a.at) - tail, len(b.at) - tail - head}}
}

func reversed(swaps []swap) []swap {
	out, by := make([]swap, len(swaps)), 0
	for i, s := range swaps {
		out[i] = swap{s.from + by, s.from + by + s.added, s.to - s.from}
		by += s.added - (s.to - s.from)
	}
	return out
}

// stays reports whether the text after the last step has what an edit of a
// step made. It looks at the texts that the place of the edit had one after
// another, and leaves out the way from a text to where it comes back. known is
// false when the place cannot be followed.
func (h history) stays(at int, e report.Edit) (stays, known bool) {
	e = trimmed(h[at].before.text, e)
	type visit struct {
		text []byte
		step int // that led to it
	}
	start := place{h[at].before.count(e.Start), h[at].before.count(e.End)}
	visits := []visit{{h[at].before.in(start), at - 1}}
	since := true // the place is known from the start on
	for i, p := at-1, start; i >= 0; i-- {
		if p, since = follow(p, h[i].back); !since {
			break
		}
		visits = append(visits, visit{h[i].before.in(p), i - 1})
	}
	slices.Reverse(visits)
	own := len(visits)
	known = true
	for i, p := at, start; i < len(h); i++ {
		if p, known = follow(p, h[i].there); !known {
			break
		}
		visits = append(visits, visit{h[i].after.in(p), i})
	}
	if len(visits) == own || bytes.Equal(visits[own-1].text, visits[own].text) {
		return false, false // the change that the edit made cannot be seen
	}
	var way []visit
	for _, v := range visits {
		if i := slices.IndexFunc(way, func(w visit) bool { return bytes.Equal(w.text, v.text) }); i >= 0 {
			way = way[:i+1]
		} else {
			way = append(way, v)
		}
	}
	stays = slices.ContainsFunc(way, func(v visit) bool { return v.step == at })
	return stays, since && known || !stays
}

// follow returns where a place is after the swaps of some stages, or false when
// one replaces a part of it together with what is around it.
func follow(p place, stages [2][]swap) (place, bool) {
	for _, swaps := range stages {
		out := p
		for _, s := range swaps {
			by := s.added - (s.to - s.from)
			inserted := s.from == s.to && p.from == p.to && s.from == p.from // into what is before one
			switch {
			case s.to <= p.from && !inserted:
				out.from, out.to = out.from+by, out.to+by
			case s.from >= p.to && !inserted:
			case s.from >= p.from && s.to <= p.to:
				out.to += by
			default:
				return p, false
			}
		}
		p = out
	}
	return p, true
}

// solid is a text with the offsets of its bytes that gofmt keeps: no white
// space, and no semicolons and commas, which depend on where the lines end.
// Places counted in those stay the same when only the layout changes.
type solid struct {
	text []byte
	at   []int
}

func newSolid(text []byte) solid {
	s := solid{text: text}
	for i, c := range text {
		if strings.IndexByte(space+";,", c) < 0 {
			s.at = append(s.at, i)
		}
	}
	return s
}

func (s solid) byte(i int) byte { return s.text[s.at[i]] }

// count returns how many solid bytes are before an offset.
func (s solid) count(offset int) int { return sort.SearchInts(s.at, offset) }

// in returns the text in a place.
func (s solid) in(p place) []byte {
	if p.from < p.to {
		return s.text[s.at[p.from] : s.at[p.to-1]+1]
	}
	start, end := 0, len(s.text)
	if p.from > 0 {
		start = s.at[p.from-1] + 1
	}
	if p.from < len(s.at) {
		end = s.at[p.from]
	}
	return s.text[start:end]
}

// trimmed returns an edit without what it replaces by the same.
func trimmed(text []byte, e report.Edit) report.Edit {
	for e.Start < e.End && e.Text != "" && text[e.Start] == e.Text[0] {
		e.Start, e.Text = e.Start+1, e.Text[1:]
	}
	for e.Start < e.End && e.Text != "" && text[e.End-1] == e.Text[len(e.Text)-1] {
		e.End, e.Text = e.End-1, e.Text[:len(e.Text)-1]
	}
	return e
}
