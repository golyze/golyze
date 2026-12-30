package escape

import (
	"regexp"
	"strings"
)

// PlainWord matches a word that a POSIX shell takes as it is.
var PlainWord = regexp.MustCompile(`^[\w./-][\w./=,:@+-]*$`)

// ShellQuote quotes a word for a POSIX shell.
func ShellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Setting sets a variable for the command behind it in a POSIX shell.
func Setting(name, value string) string {
	if !PlainWord.MatchString(value) {
		value = ShellQuote(value)
	}
	return name + "=" + value
}
