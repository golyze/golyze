package fix

import (
	"bytes"
	"go/scanner"
	"go/token"
	"slices"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/report"
)

// space is what separates the tokens of a file.
const space = " \t\r\n"

// lines fits edits to a file, for one that is not formatted afterwards.
type lines struct {
	src    []byte
	tokens func() []span
}

// span is a token or a comment of a file. An analyzer that asks go/ast for the
// end of a comment gets short: in a comment of several lines, go/ast does not
// count the \r of the line ends.
type span struct{ start, short, end int }

func newLines(src []byte) *lines {
	return &lines{src: src, tokens: sync.OnceValue(func() []span { return spans(src) })}
}

func spans(src []byte) []span {
	var out []span
	var s scanner.Scanner
	s.Init(token.NewFileSet().AddFile("", 1, len(src)), src, nil, scanner.ScanComments)
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			return out
		}
		if tok == token.SEMICOLON && lit != ";" {
			continue // not in the text
		}
		t := span{start: int(pos) - 1, end: int(s.End()) - 1}
		t.short = t.end
		if tok == token.COMMENT && strings.HasPrefix(lit, "/*") {
			t.short = t.start + len(lit)
		}
		out = append(out, t)
	}
}

// fit returns the edits of one fix to the file, in order, so that what they
// add ends its lines as the file does, and that those which only add or remove
// blank lines do nothing else. Linters rely on gofmt for that: they put a line
// end before a statement, after its indentation, or in place of all that is
// before it, and some add one too many.
func (l *lines) fit(in []report.Edit) []report.Edit {
	plain := make([]report.Edit, len(in))
	for i, e := range in {
		e.Text = withEnds(e.Text, l.eol(e.Start))
		plain[i] = l.afterComment(e)
	}
	var out []report.Edit
	for i := 0; i < len(plain); i++ {
		e := plain[i]
		if !l.isBlank(e) {
			if e.Start < e.End || e.Text != "" {
				out = append(out, e)
			}
			continue
		}
		// Several between the same tokens are one change.
		for i+1 < len(plain) && plain[i+1].Start >= e.End && l.isBlank(plain[i+1]) && l.isSpace(e.End, plain[i+1].Start) {
			i++
			next := plain[i]
			e.Text += string(l.src[e.End:next.Start]) + next.Text
			e.End = next.End
		}
		if e = l.blankLines(e); e.Start < e.End || e.Text != "" {
			out = append(out, e)
		}
	}
	for i := 1; i < len(out); i++ {
		if out[i].Start < out[i-1].End {
			return plain // another edit of the fix changes the space around too
		}
	}
	return out
}

// isBlank reports whether an edit leaves nothing but line ends.
func (l *lines) isBlank(e report.Edit) bool {
	if e.Text == "" {
		return l.isSpace(e.Start, e.End) && bytes.IndexByte(l.src[e.Start:e.End], '\n') >= 0
	}
	return strings.Contains(e.Text, "\n") && strings.Trim(e.Text, "\r\n") == ""
}

func (l *lines) isSpace(start, end int) bool {
	return len(bytes.Trim(l.src[start:end], space)) == 0
}

// afterComment moves the start of an edit that leaves line ends or nothing from
// where go/ast says that a comment ends, or from the start of a line after
// that, to its end. The edit would cut off its */, and comment out code. One
// that ends in the comment too would remove lines of it, and does nothing.
func (l *lines) afterComment(e report.Edit) report.Edit {
	if strings.Trim(e.Text, "\r\n") != "" || !bytes.Contains(l.src, []byte("\r")) {
		return e
	}
	if e.Text == "" && bytes.IndexByte(l.src[e.Start:e.End], '\n') < 0 {
		return e // no line
	}
	i, _ := slices.BinarySearchFunc(l.tokens(), e.Start, func(t span, at int) int { return t.end - at })
	if i == len(l.tokens()) {
		return e
	}
	t := l.tokens()[i]
	if t.short == t.end || e.Start <= t.start || e.Start == t.end || e.Start < t.short && e.End < t.end {
		return e
	}
	e.Start, e.End = t.end, max(e.End, t.end)
	if e.Text == "" && bytes.IndexByte(l.src[e.Start:e.End], '\n') >= 0 {
		e.Text = l.eol(e.Start) // it was to remove whole lines
	}
	return e
}

// blankLines returns an edit that has the line ends of a blank one, but one
// blank line at most, as gofmt leaves it, and the indentation that the next
// token has. It has no text and no range when nothing changes.
func (l *lines) blankLines(e report.Edit) report.Edit {
	start := len(bytes.TrimRight(l.src[:e.Start], space))
	end := len(l.src) - len(bytes.TrimLeft(l.src[e.End:], space))
	if _, ok := slices.BinarySearchFunc(l.tokens(), end, func(t span, at int) int { return t.start - at }); !ok && end < len(l.src) {
		return e // in a string or a comment
	}
	above := string(l.src[start:e.Start])
	all := strings.SplitAfter(above+e.Text+string(l.src[e.End:end]), "\n")
	if len(all) == 1 {
		return e // an edit that joins two lines
	}
	eol := l.eol(e.Start)
	first := eol
	if strings.Contains(above, "\n") {
		first = all[0]
	}
	line, _ := lineOf(l.src, end, end)
	rest := l.src[line:]
	text := first + strings.Repeat(eol, min(len(all)-2, 1)) + string(rest[:len(rest)-len(bytes.TrimLeft(rest, " \t"))])

	// Only what differs, so that two fixes with the same result share the edit.
	old := string(l.src[start:end])
	same := 0
	for same < min(len(old), len(text)) && old[same] == text[same] {
		same++
	}
	start, old, text = start+same, old[same:], text[same:]
	for old != "" && text != "" && old[len(old)-1] == text[len(text)-1] {
		end, old, text = end-1, old[:len(old)-1], text[:len(text)-1]
	}
	return report.Edit{File: e.File, Start: start, End: end, Text: text}
}

// eol returns how the line before the one at an offset ends, or the first one.
func (l *lines) eol(at int) string {
	i := bytes.LastIndexByte(l.src[:at], '\n')
	if i < 0 {
		i = bytes.IndexByte(l.src, '\n')
	}
	if i > 0 && l.src[i-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

// withEnds returns text for a file whose lines end with eol.
func withEnds(text, eol string) string {
	if eol == "\n" {
		return text
	}
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", eol)
}
