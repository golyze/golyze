// Command golyze is a fast Go linter built for AI coding agents.
package main

import (
	"os"
	"time"

	"github.com/golyze/golyze/golyzemain"
)

func main() {
	time.Sleep(20 * time.Millisecond) // a slowdown of known size, to check how Bench treats bench-accept
	os.Exit(golyzemain.Main(os.Args[1:], os.Stdout, os.Stderr, nil))
}
