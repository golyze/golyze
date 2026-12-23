package upstream

import (
	"slices"
	"strings"
)

const (
	diffContext = 2       // lines around a change
	maxDiffWork = 4000000 // pairs of lines to compare
)

// diffText returns the lines that differ between two pieces of code, marked as
// in a unified diff, with some around them. The indentation and empty lines do
// not count.
func diffText(a, b string) string {
	x, y := codeLines(a), codeLines(b)
	same := func(i, j int) bool { return strings.TrimSpace(x[i]) == strings.TrimSpace(y[j]) }
	// common[i][j] is the length of the longest common subsequence of x[i:] and
	// y[j:]. Without it, all lines count as different.
	common := make([][]int32, len(x)+1)
	small := (len(x)+1)*(len(y)+1) <= maxDiffWork
	if small {
		for i := range common {
			common[i] = make([]int32, len(y)+1)
		}
		for i := range slices.Backward(x) {
			for j := range slices.Backward(y) {
				if same(i, j) {
					common[i][j] = common[i+1][j+1] + 1
				} else {
					common[i][j] = max(common[i+1][j], common[i][j+1])
				}
			}
		}
	}

	var lines []string
	for i, j := 0, 0; i < len(x) || j < len(y); {
		switch {
		case small && i < len(x) && j < len(y) && same(i, j):
			lines = append(lines, " "+y[j])
			i, j = i+1, j+1
		case i < len(x) && (!small || j == len(y) || common[i+1][j] >= common[i][j+1]):
			lines = append(lines, "-"+x[i])
			i++
		default:
			lines = append(lines, "+"+y[j])
			j++
		}
	}

	shown := make([]bool, len(lines))
	for i, l := range lines {
		if l[0] != ' ' {
			for k := max(i-diffContext, 0); k <= min(i+diffContext, len(lines)-1); k++ {
				shown[k] = true
			}
		}
	}
	var out strings.Builder
	gap := false
	for i, l := range lines {
		if !shown[i] {
			gap = out.Len() > 0
			continue
		}
		if gap {
			out.WriteString("...\n")
			gap = false
		}
		out.WriteString(l + "\n")
	}
	return out.String()
}

func codeLines(code string) []string {
	var out []string
	for l := range strings.SplitSeq(code, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}
