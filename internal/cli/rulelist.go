package cli

import (
	"flag"
	"fmt"

	"github.com/golyze/golyze/internal/linters"
)

var ruleListCommand = command{
	name:  "rule list",
	usage: "golyze rule list",
	about: "List every built-in rule",
	setup: func(*flag.FlagSet) runFunc { return ruleList },
}

func ruleList(inv invocation) int {
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			fmt.Fprintf(inv.stdout, "%s%s\t%s\n", c.ID(), presetMark(c.Recommended(), c.Modern()), c.Doc)
		}
	}
	return 0
}

// presetMark follows the ID of a rule in a list of rules. No rule is in both
// presets.
func presetMark(recommended, modern bool) string {
	switch {
	case recommended:
		return " (recommended)"
	case modern:
		return " (modern)"
	}
	return ""
}
