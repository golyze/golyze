package report

import "strings"

// The hint of golyze's own rules is no help with the code but the step to take
// next. Its last line can be a command, which stands at the end of a line, with
// nothing after it that would be copied along.

// hintLines is the hint of an issue as the text format has it.
func (is Issue) hintLines() string {
	if is.Linter == OwnLinter {
		return "\tnext: " + strings.ReplaceAll(is.Hint, "\n", "\n\t      ") + "\n"
	}
	return "\thint: " + is.Hint + "\n"
}

// inlineHint is the hint of an issue on its line.
func (is Issue) inlineHint() string {
	if is.Linter == OwnLinter {
		return "; next: " + strings.ReplaceAll(is.Hint, "\n", " ")
	}
	return " (hint: " + is.Hint + ")"
}
