package escape

import (
	"github.com/golyze/golyze/internal/lazyregexp"
	"regexp"
	"strings"
)

// Command is a command line for a POSIX shell that golyze prints for somebody to run. Its
// methods are the only way to put a path or a name into one, so that no message can leave
// out a quote, or the "./" before a path that the command would take for an option. Printed
// with %s, it has its special characters escaped. The zero value is no command.
type Command struct{ line string }

// NewCommand returns a program with its first arguments, such as golyze baseline update.
func NewCommand(words ...string) Command { return Command{}.Words(words...) }

// IsZero reports whether there is no command.
func (c Command) IsZero() bool { return c.line == "" }

// String is the command in golyze's output.
func (c Command) String() string { return Text(c.line) }

// Raw is the command as a shell takes it, for JSON and for a text that is escaped as a
// whole.
func (c Command) Raw() string { return c.line }

// Words adds flags, and values that no command takes for a path, such as a rule ID.
func (c Command) Words(words ...string) Command {
	for _, w := range words {
		c.add(quoted(w, plainWord.Get()))
	}
	return c
}

// Flag adds a flag with its value.
func (c Command) Flag(name, value string) Command {
	c.add(name)
	c.add(quoted(value, plainPath.Get()))
	return c
}

// Paths adds paths, or the patterns of packages.
func (c Command) Paths(paths ...string) Command {
	for _, p := range paths {
		c.add(quoted(operand(p), plainPath.Get()))
	}
	return c
}

// QuotedPaths is Paths with quotes also where a shell needs none.
func (c Command) QuotedPaths(paths ...string) Command {
	for _, p := range paths {
		c.add(quote(operand(p)))
	}
	return c
}

// Placeholder adds what the reader replaces, such as <file>, as it is.
func (c Command) Placeholder(text string) Command {
	c.add(text)
	return c
}

// With adds all of another command line, such as the arguments for one.
func (c Command) With(more Command) Command {
	c.add(more.line)
	return c
}

// Set sets a variable for a command that With adds.
func (c Command) Set(name, value string) Command {
	c.add(name + "=" + quoted(value, plainWord.Get()))
	return c
}

// In returns the command for a shell in another directory than the one to run it in.
func (c Command) In(dir string) Command {
	return Command{"(cd " + quote(operand(dir)) + " && " + c.line + ")"}
}

func (c *Command) add(text string) {
	if c.line != "" && text != "" {
		c.line += " "
	}
	c.line += text
}

var (
	plainWord = lazyregexp.New(`^[\w./-][\w./=,:@+-]*$`)
	plainPath = lazyregexp.New(`^[\w./][\w./-]*$`)
)

// quoted quotes what is not plain, which a shell takes as it is.
func quoted(s string, plain *regexp.Regexp) string {
	if plain.MatchString(s) {
		return s
	}
	return quote(s)
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// operand returns a path so that no command takes it for an option. Quotes do not help
// there, and not every command takes a "--" in front.
func operand(path string) string {
	if strings.HasPrefix(path, "-") {
		return "./" + path
	}
	return path
}
