package report

import (
	"fmt"
	"strings"

	"github.com/golyze/golyze/internal/escape"
)

// The hint of golyze's rules about itself is no help with the code but the step to take
// next. Its last line can be a command, which stands at the end of a line, with
// nothing after it that would be copied along.

// hintLines is the hint of an issue as the text format has it.
func (is Issue) hintLines() string {
	label := "hint: "
	if is.aboutGolyze() {
		label = "next: "
	}
	return "\t" + label + strings.Join(escape.Lines(is.Hint), "\n\t      ") + "\n"
}

// Message is the text of an issue and its hint, as the text format has them, for
// an editor that shows the place, the level and the rule itself.
func (is Issue) Message() string {
	_, _, text := is.parts(func(p string) string { return p })
	if is.Hint != "" {
		text += "\n" + strings.ReplaceAll(strings.TrimSpace(is.hintLines()), "\n\t", "\n")
	}
	return text
}

// parts are what the text format puts on the line of an issue. A message can
// quote code of several lines.
func (is Issue) parts(rel func(string) string) (at, rule, text string) {
	at = fmt.Sprintf("%s:%d:%d", escape.Text(rel(is.Pos.Filename)), is.Pos.Line, is.Pos.Column)
	return at, escape.Text(is.Rule), escape.Line(RelativeText(is, rel))
}
