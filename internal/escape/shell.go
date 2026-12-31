package escape

import (
	"regexp"
	"strings"
)

// PlainWord matches a word that a POSIX shell takes as it is.
var PlainWord = regexp.MustCompile(`^[\w./-][\w./=,:@+-]*$`)

// ShellQuote quotes a word for a POSIX shell. A path that a command takes as an argument
// needs Operand too.
func ShellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Operand returns a path so that no command takes it for an option. Quotes do not help
// there, and not every command takes a "--" in front.
func Operand(path string) string {
	if strings.HasPrefix(path, "-") {
		return "./" + path
	}
	return path
}

// Setting sets a variable for the command behind it in a POSIX shell.
func Setting(name, value string) string {
	if !PlainWord.MatchString(value) {
		value = ShellQuote(value)
	}
	return name + "=" + value
}
