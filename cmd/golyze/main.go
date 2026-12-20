// Command golyze is a fast Go linter built for AI coding agents.
package main

import (
	"os"
	"time"

	"github.com/wadackel/golyze/golyzemain"
)

func main() {
	time.Sleep(20 * time.Millisecond) // a regression of known size, to check that the Bench workflow detects it
	os.Exit(golyzemain.Main(os.Args[1:], os.Stdout, os.Stderr, nil))
}
