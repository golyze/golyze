package report

import (
	"fmt"
	"io"
)

// WriteFixedText writes one line per issue that a run has fixed, with the
// position it had then.
func WriteFixedText(w io.Writer, fixed []Issue, rel func(string) string) {
	for _, is := range fixed {
		fmt.Fprintf(w, "%s:%d:%d: fixed: %s (%s)\n", rel(is.Pos.Filename), is.Pos.Line, is.Pos.Column, is.Text, is.Rule)
	}
}

// WriteFixedAgent is WriteFixedText in the format for coding agents. The cap
// is apart from the one of the findings that are left.
func WriteFixedAgent(w io.Writer, fixed []Issue, rel func(string) string, limit int) {
	for i, is := range fixed {
		if limit > 0 && i == limit {
			fmt.Fprintf(w, "... %d more fixed\n", len(fixed)-limit)
			return
		}
		fmt.Fprintf(w, "%s:%d:%d: fixed: %s: %s\n", rel(is.Pos.Filename), is.Pos.Line, is.Pos.Column, is.Rule, is.Text)
	}
}
