package engine

import (
	"fmt"
	"slices"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/rulescan"
)

// StatefulRule is one of GoRules that cannot run on two packages at once (see
// rulescan.Stateful).
type StatefulRule struct {
	Rule   int // in GoRules
	Group  int
	Writes []string
}

// GoRulesStateful are the stateful ones of GoRules.
var GoRulesStateful []StatefulRule

// StatefulRules finds the rules that found names in the list of all rules, to which
// each of modules, given by import path, adds as many as counts says.
func StatefulRules(found []rulescan.Stateful, modules []string, counts []int) []StatefulRule {
	var out []StatefulRule
	for _, s := range found {
		for _, i := range rulesAt(s.Module, s.Rule, modules, counts) {
			out = append(out, StatefulRule{i, s.Group, s.Writes})
		}
	}
	return out
}

// GoRulesOpening says, for each of GoRules that can open files by itself, where (see
// rulescan.Opening).
var GoRulesOpening map[int][]string

// OpeningRules is StatefulRules for the rules that open files by themselves.
func OpeningRules(found []rulescan.Opening, modules []string, counts []int) map[int][]string {
	out := map[int][]string{}
	for _, o := range found {
		for _, i := range rulesAt(o.Module, o.Rule, modules, counts) {
			out[i] = o.Uses
		}
	}
	return out
}

// rulesAt returns the places in the list of all rules of the one that a scan names by
// its module and its place there, or of all rules of the module when that is negative.
func rulesAt(module string, rule int, modules []string, counts []int) []int {
	m := slices.Index(modules, module)
	if m < 0 || m >= len(counts) {
		return nil
	}
	first := 0
	for _, n := range counts[:m] {
		first += n
	}
	if rule >= 0 {
		return []int{first + rule}
	}
	var all []int
	for i := range counts[m] {
		all = append(all, first+i)
	}
	return all
}

// statefulGroups returns driver.Options.Alone for checks, and what to log about it.
func statefulGroups(checks []*linters.Check) (alone map[*analysis.Analyzer]int, reasons []string) {
	enabled := map[*analysis.Analyzer]*linters.Check{}
	for _, c := range checks {
		if isGoRule(c) {
			enabled[c.Analyzer] = c
		}
	}
	// What golyze's own linters require, such as an SSA form, takes long and keeps no
	// state.
	builtin := map[*analysis.Analyzer]bool{}
	same := map[int]int{} // the group that one became a part of
	numberOf := func(g int) int {
		for {
			to, ok := same[g]
			if !ok {
				return g
			}
			g = to
		}
	}
	for _, s := range GoRulesStateful {
		if s.Rule >= len(GoRules) || enabled[GoRules[s.Rule]] == nil {
			continue
		}
		if alone == nil {
			alone = map[*analysis.Analyzer]int{}
			var own []*analysis.Analyzer
			for _, l := range linters.All() {
				if l.Name == "local" {
					continue
				}
				for _, c := range l.Checks {
					own = append(own, c.Analyzer)
				}
			}
			for _, a := range driver.Closure(own) {
				builtin[a] = true
			}
		}
		rule := GoRules[s.Rule]
		group := numberOf(s.Group)
		for _, a := range driver.Closure([]*analysis.Analyzer{rule}) {
			if a != rule && builtin[a] {
				continue
			}
			// Another rule can require the same analyzer.
			if g, ok := alone[a]; ok && numberOf(g) != group {
				same[group] = numberOf(g)
				group = numberOf(g)
			}
			alone[a] = group
		}
		why := fmt.Sprintf("local/%s runs on one package at a time: %s", rule.Name, s.Writes[0])
		if n := len(s.Writes) - 1; n > 0 {
			why += fmt.Sprintf(", and in %d more place%s", n, map[bool]string{true: "s"}[n > 1])
		}
		reasons = append(reasons, why)
	}
	for a, g := range alone {
		alone[a] = numberOf(g)
	}
	return alone, reasons
}
