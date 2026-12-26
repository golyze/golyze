package fix

import (
	"slices"

	"github.com/golyze/golyze/internal/report"
)

// Wrote returns which fix wrote the code at an offset of a file as the pass left it:
// its index in Made. It is false when none did, or more than one, or when that
// cannot be told, as in an import that the repair of the imports added.
//
// A fix can put its text around code that stays, such as f(x) for x. That code
// counts as written when nothing but the one fix changes its line.
func (p *Pass) Wrote(name string, offset int) (int, bool) {
	i := slices.IndexFunc(p.Files, func(f File) bool { return f.Name == name })
	if i < 0 {
		return 0, false
	}
	f, edits := p.Files[i], p.taken[name]
	text := edits.apply(f.Before)
	applied, after := newSolid(text), newSolid(f.After)
	n := after.count(offset)
	at, ok := follow(place{n, n + 1}, [2][]swap{reversed(tidied(applied, after))})
	if !ok || at.to != at.from+1 || at.from >= len(applied.at) {
		return 0, false
	}
	offset = applied.at[at.from]
	lineOf := func(at int) (from, to int) {
		from, to = at, at
		for from > 0 && text[from-1] != '\n' {
			from--
		}
		for to < len(text) && text[to] != '\n' {
			to++
		}
		return from, to
	}
	from, to := lineOf(offset)
	var changes, around []report.Edit // at the offset, and on its line
	before, behind, by := false, false, 0
	for _, e := range edits {
		start := e.Start + by
		end := start + len(e.Text)
		by += len(e.Text) - (e.End - e.Start)
		if start <= offset && offset < end {
			changes = append(changes, e)
		}
		if start <= to && end >= from {
			around = append(around, e)
			before, behind = before || end <= offset, behind || start > offset
		}
	}
	if len(changes) == 0 {
		if !before || !behind {
			return 0, false
		}
		changes = around
	}
	var owners []int
	for j, made := range p.Made {
		if slices.ContainsFunc(made, func(e report.Edit) bool { return slices.Contains(changes, e) }) {
			owners = append(owners, j)
		}
	}
	if len(owners) != 1 {
		return 0, false
	}
	return owners[0], true
}
