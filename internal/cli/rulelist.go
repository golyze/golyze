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
			fmt.Fprintf(inv.stdout, "%s%s\t%s\n", c.ID(), recommendedMark(c.Recommended()), c.Doc)
		}
	}
	return 0
}

// recommendedMark follows the ID of a rule in a list of rules.
func recommendedMark(recommended bool) string {
	if recommended {
		return " (recommended)"
	}
	return ""
}
