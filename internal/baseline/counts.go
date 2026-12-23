package baseline

import "strings"

// Counts are the numbers of entries.
type Counts struct {
	// Violations of the rule of the entry, and Suppressions that name it.
	Violations, Suppressions map[Entry]int
}

// section is one kind of Counts, as files name it.
type section struct {
	name string
	of   map[Entry]int
}

func (c Counts) sections() [2]section {
	return [...]section{{"violations", c.Violations}, {"suppressions", c.Suppressions}}
}

func (c Counts) empty() bool { return len(c.Violations)+len(c.Suppressions) == 0 }

// kinds names the kinds that there are any of.
func (c Counts) kinds() string {
	var names []string
	for _, s := range c.sections() {
		if len(s.of) > 0 {
			names = append(names, s.name)
		}
	}
	return strings.Join(names, " and ")
}

// Total returns the sums.
func (c Counts) Total() Total {
	sum := func(of map[Entry]int) int {
		n := 0
		for _, m := range of {
			n += m
		}
		return n
	}
	return Total{sum(c.Violations), sum(c.Suppressions)}
}

// Total is a number of violations and one of suppressions.
type Total struct{ Violations, Suppressions int }
