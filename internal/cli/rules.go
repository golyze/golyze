package cli

import (
	"flag"
	"fmt"

	"github.com/golyze/golyze/internal/linters"
)

var rulesCommand = command{
	name:  "rules",
	usage: "golyze rules",
	setup: func(*flag.FlagSet) runFunc { return rules },
}

func rules(inv invocation) int {
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			def := ""
			if c.Default {
				def = " (default)"
			}
			fmt.Fprintf(inv.stdout, "%s%s\t%s\n", c.ID(), def, c.Doc)
		}
	}
	return 0
}
