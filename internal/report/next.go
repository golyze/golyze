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

// inlineHint is the hint of an issue on its line.
func (is Issue) inlineHint() string {
	if is.aboutGolyze() {
		return "; next: " + escape.Line(is.Hint)
	}
	return " (hint: " + escape.Line(is.Hint) + ")"
}

// parts are what the text formats put on the line of an issue. A message can
// quote code of several lines.
func (is Issue) parts(rel func(string) string) (at, rule, text string) {
	at = fmt.Sprintf("%s:%d:%d", escape.Text(rel(is.Pos.Filename)), is.Pos.Line, is.Pos.Column)
	return at, escape.Text(is.Rule), escape.Line(is.Text)
}
