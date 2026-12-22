package cli

import (
	"flag"
	"fmt"
)

const version = "0.0.0-poc"

var versionCommand = command{
	name:  "version",
	usage: "golyze version",
	setup: func(*flag.FlagSet) runFunc { return printVersion },
}

func printVersion(inv invocation) int {
	fmt.Fprintln(inv.stdout, "golyze", version)
	return 0
}
