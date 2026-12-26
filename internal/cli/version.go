package cli

import (
	"flag"
	"fmt"
	"runtime/debug"
)

var versionCommand = command{
	name:  "version",
	usage: "golyze version",
	about: "Print the version",
	setup: func(*flag.FlagSet) runFunc { return printVersion },
}

func printVersion(inv invocation) int {
	fmt.Fprintln(inv.stdout, "golyze", version())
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
