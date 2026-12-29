package engine

import (
	"slices"

	"github.com/golyze/golyze/internal/report"
)

func sameOrNew(same bool) string {
	if same {
		return "same"
	}
	return "new"
}

// sameIssues tells whether a reader of the two reports sees the same.
func sameIssues(a, b []report.Issue) bool {
	return slices.EqualFunc(a, b, func(x, y report.Issue) bool {
		return x.Rule == y.Rule && x.Text == y.Text && x.Pos == y.Pos
	})
}
