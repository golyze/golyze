package outcomes

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"slices"
)

// around is how many lines on each side of a finding tell its line from others
// with the same text, and a line that was removed from one that changed.
const around = 5

// Hash tells apart settings and directories.
func Hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:4])
}

// lineHash is so short that many texts share one: it has to tell apart the lines of
// a declaration, and a longer one would confirm any guess at a password in the line.
func lineHash(text []byte) string {
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:2])
}

// Text is the lines of a file.
type Text struct {
	lines [][]byte
	// hashes are those of the lines that were asked for.
	hashes map[int]string
}

// NewText splits a file.
func NewText(src []byte) Text {
	return Text{bytes.Split(src, []byte("\n")), map[int]string{}}
}

// Len is the number of the last line.
func (t Text) Len() int { return len(t.lines) }

// hash returns the hash of a line, numbered from 1, without the space around it.
// It is empty for a blank line and for one that is not there.
func (t Text) hash(line int) string {
	if line < 1 || line > len(t.lines) {
		return ""
	}
	h, ok := t.hashes[line]
	if !ok {
		if text := bytes.TrimSpace(t.lines[line-1]); len(text) > 0 {
			h = lineHash(text)
		}
		t.hashes[line] = h
	}
	return h
}

// beside returns the numbers of the nearest lines that are not blank before line,
// or after it with step 1, the nearest first.
func (t Text) beside(line, step int) []int {
	var out []int
	for l := line + step; l >= 1 && l <= len(t.lines) && len(out) < around; l += step {
		if t.hash(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// Place notes in a finding the line that it is on. It is false when there is no such
// line or nothing on it.
func (t Text) Place(o *Open, line int) bool {
	own := t.hash(line)
	if own == "" {
		return false
	}
	before := t.beside(line, -1)
	slices.Reverse(before)
	o.Line, o.At, o.Lines = line, len(before), nil
	for _, l := range slices.Concat(before, []int{line}, t.beside(line, 1)) {
		o.Lines = append(o.Lines, t.hash(l))
	}
	return true
}

func (o Open) valid() bool { return o.At >= 0 && o.At < len(o.Lines) }

// Holds reports whether the line of a finding is where it was.
func (t Text) Holds(o Open) bool { return o.valid() && t.hash(o.Line) == o.Lines[o.At] }

// Has reports whether a line has the text of a finding's line.
func (t Text) Has(o Open, line int) bool { return o.valid() && t.hash(line) == o.Lines[o.At] }

// Like reports whether a line has the text of a finding's line, and at least half of
// the lines around it are the same.
func (t Text) Like(o Open, line int) bool {
	var now Open
	if !t.Has(o, line) || !t.Place(&now, line) {
		return false
	}
	same := 0
	for i, h := range o.Lines {
		if j := now.At + i - o.At; i != o.At && j >= 0 && j < len(now.Lines) && now.Lines[j] == h {
			same++
		}
	}
	return 2*same >= len(o.Lines)-1
}

// Find looks for the line of a finding in a declaration from one line to another.
// It returns its number now, or else 0 and the lines that are in its place, which
// are none when it was removed.
//
// It keeps as many of the lines around it as it can in their order. Where that
// leaves a choice between the line and another, it takes the other: the same text
// further away is most often another line.
func (t Text) Find(o Open, from, to int) (line int, instead []int) {
	if !o.valid() {
		return 0, nil
	}
	first, last := t.beside(from, -1), t.beside(to, 1)
	slices.Reverse(first)
	now := first
	for l := from; l <= to; l++ {
		if t.hash(l) != "" {
			now = append(now, l)
		}
	}
	now = append(now, last...)
	hashes := make([]string, len(now))
	for j, l := range now {
		hashes[j] = t.hash(l)
	}
	inside := func(l int) bool { return l >= from && l <= to }
	// score is what it is worth to take an old line for one now, or 0.
	score := func(i, j int) int {
		switch {
		case o.Lines[i] != hashes[j]:
			return 0
		case i == o.At && inside(now[j]):
			return 2
		// What stands outside the declaration is still on its side of the line.
		case i < o.At && now[j] <= to, i > o.At && now[j] >= from:
			return 3
		}
		return 0
	}
	// best[i][j] is the best sum for the old lines from i and those now from j.
	best := make([][]int, len(o.Lines)+1)
	best[len(o.Lines)] = make([]int, len(now)+1)
	for i := len(o.Lines) - 1; i >= 0; i-- {
		best[i] = make([]int, len(now)+1)
		for j := len(now) - 1; j >= 0; j-- {
			best[i][j] = max(best[i+1][j], best[i][j+1])
			if s := score(i, j); s > 0 {
				best[i][j] = max(best[i][j], s+best[i+1][j+1])
			}
		}
	}
	start, end := 0, len(now)
	for i, j := 0, 0; i < len(o.Lines) && j < len(now); {
		s := score(i, j)
		switch {
		case s > 0 && best[i][j] == s+best[i+1][j+1]:
			switch {
			case i == o.At:
				return now[j], nil
			case i < o.At:
				start = j + 1
			case end == len(now): // the first line after it that is still there
				end = j
			}
			i, j = i+1, j+1
		case best[i][j] == best[i+1][j]:
			i++
		default:
			j++
		}
	}
	for _, l := range now[start:end] {
		if inside(l) {
			instead = append(instead, l)
		}
	}
	return 0, instead
}
