// Command golt is a fast Go linter built for AI coding agents.
package main

import (
	"os"
	"runtime/debug"

	"github.com/wadackel/golt/internal/cli"
)

func main() {
	tuneGC()
	os.Exit(cli.Main(os.Args[1:], os.Stdout, os.Stderr))
}

// tuneGC turns off proportional GC for this short-lived process and
// collects only past a memory limit. A run allocates its whole working set
// up front and keeps most of it to the end, so the default GOGC=100 spends
// a third of the CPU on collections that free little.
func tuneGC() {
	if os.Getenv("GOGC") != "" || os.Getenv("GOMEMLIMIT") != "" {
		return
	}
	debug.SetGCPercent(-1)
	debug.SetMemoryLimit(3 << 30)
}
