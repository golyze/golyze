package cli

import (
	"flag"
	"fmt"
)

const version = "0.0.0-poc"

// honorsForeign is what a golyze with honorForeign says of itself.
const honorsForeign = "built with golyze_honor_foreign: //nolint and the comments of other linters hide findings"

var versionCommand = command{
	name:  "version",
	usage: "golyze version",
	setup: func(*flag.FlagSet) runFunc { return printVersion },
}

func printVersion(inv invocation) int {
	fmt.Fprintln(inv.stdout, "golyze", version)
	if honorForeign {
		fmt.Fprintln(inv.stdout, honorsForeign)
	}
	return 0
}
