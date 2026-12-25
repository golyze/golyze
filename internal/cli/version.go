package cli

import (
	"flag"
	"fmt"
	"runtime/debug"
)

// honorsForeign is what a golyze with honorForeign says of itself.
const honorsForeign = "built with golyze_honor_foreign: //nolint and the comments of other linters hide findings"

var versionCommand = command{
	name:  "version",
	usage: "golyze version",
	about: "Print the version",
	setup: func(*flag.FlagSet) runFunc { return printVersion },
}

func printVersion(inv invocation) int {
	fmt.Fprintln(inv.stdout, "golyze", version())
	if honorForeign {
		fmt.Fprintln(inv.stdout, honorsForeign)
	}
	return 0
}

// version is what the go command recorded: the tag of a release, whether it was
// downloaded or installed with `go install`, and otherwise the commit.
func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "(devel)"
}
