package driver

import (
	"golang.org/x/tools/go/analysis"
)

// aloneGroups completes Options.Alone, for the analyzers of all: it numbers the
// groups from 1 on, and has each analyzer by the original of its copies.
//
// The analyzers of a group run on a package as one task. So one that stands between
// two of them, because it requires one and is required by the other, has to be in the
// group too, or the task would wait for itself. For the same reason, two groups of
// which each requires something of the other are one.
func aloneGroups(alone map[*analysis.Analyzer]int, x *exactCopies, all []*analysis.Analyzer) map[*analysis.Analyzer]int {
	if len(alone) == 0 {
		return nil
	}
	group := map[*analysis.Analyzer]int{}
	numbers := map[int]int{}
	for _, a := range all {
		g, ok := alone[x.original(a)]
		if !ok {
			continue
		}
		if numbers[g] == 0 {
			numbers[g] = len(numbers) + 1
		}
		group[x.original(a)] = numbers[g]
	}
	// below has, for each analyzer, all that it takes, itself included.
	below := map[*analysis.Analyzer]map[*analysis.Analyzer]bool{}
	for _, a := range all {
		a := x.original(a)
		if below[a] == nil {
			below[a] = map[*analysis.Analyzer]bool{}
		}
		for _, r := range Closure([]*analysis.Analyzer{a}) {
			below[a][r] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for a, taken := range below {
			for b := range taken {
				g := group[b]
				if g == 0 || group[a] == g {
					continue
				}
				for m, of := range group {
					if of != g || !below[m][a] {
						continue
					}
					// m requires a, which requires b.
					if from := group[a]; from != 0 {
						for other, its := range group {
							if its == from {
								group[other] = g
							}
						}
					}
					group[a] = g
					changed = true
					break
				}
			}
		}
	}
	return group
}
