// Package escape keeps text from other places in its place in golyze's output:
// on one line, and as a terminal shows it.
package escape

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// special is what makes a line of output look like others: line breaks,
// escape sequences and marks that reorder text.
func special(r rune) bool {
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp)
}

// Needed reports whether golyze cannot print a text as it is, such as in a command to
// paste.
func Needed(s string) bool { return strings.ContainsFunc(s, special) }

// Text writes the special characters of a text, and the bytes that are not
// UTF-8, as Go does.
func Text(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case special(r):
			q := strconv.QuoteRuneToASCII(r)
			b.WriteString(q[1 : len(q)-1])
		default:
			b.WriteRune(r)
		}
		i += size
	}
	return b.String()
}

// Lines is Text for each line of a text. Tabs, which Go code is indented
// with, become spaces.
func Lines(s string) []string {
	lines := strings.Split(strings.TrimRight(s, "\r\n"), "\n")
	for i, line := range lines {
		lines[i] = Text(strings.ReplaceAll(strings.TrimSuffix(line, "\r"), "\t", " "))
	}
	return lines
}

// Line puts a text of several lines on one, without their indentation.
func Line(s string) string {
	var out []string
	for _, line := range Lines(s) {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, " ")
}
