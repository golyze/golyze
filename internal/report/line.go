package report

import (
	"fmt"

	"github.com/golyze/golyze/internal/escape"
)

// Message is the text of an issue as the text format has it, for an editor that
// shows the place, the level and the rule itself.
func (is Issue) Message() string {
	_, _, text := is.parts(func(p string) string { return p })
	return text
}

// parts are what the text format puts on the line of an issue. A message can
// quote code of several lines.
func (is Issue) parts(rel func(string) string) (at, rule, text string) {
	at = fmt.Sprintf("%s:%d:%d", escape.Text(rel(is.Pos.Filename)), is.Pos.Line, is.Pos.Column)
	return at, escape.Text(is.Rule), escape.Line(RelativeText(is, rel))
}
