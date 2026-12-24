package report

import (
	"fmt"
	"io"
)

// WriteFixedText writes one line per issue that a run has fixed, with the
// position it had then. The limit is apart from the one of the findings that
// are left.
func WriteFixedText(w io.Writer, fixed []Issue, rel func(string) string, limit int) {
	for i, is := range fixed {
		if limit > 0 && i == limit {
			fmt.Fprintf(w, "... %d more fixed\n", len(fixed)-limit)
			return
		}
		at, rule, text := is.parts(rel)
		fmt.Fprintf(w, "%s: fixed: %s (%s)\n", at, text, rule)
	}
}
