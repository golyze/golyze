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

// BuiltBy is the version of the golyze that built this one with Go rules, or "" in
// one without them. golyzemain sets it.
var BuiltBy string

// version is what the go command recorded: the tag of a release, whether it was
// downloaded or installed with `go install`, and otherwise the commit. In a golyze
// with Go rules it is that of the golyze that built it.
func version() string {
	if BuiltBy != "" {
		return BuiltBy
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "(devel)"
}
