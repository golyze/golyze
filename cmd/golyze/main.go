// Command golyze is a fast Go linter built for AI coding agents.
package main

import (
	"os"

	"github.com/wadackel/golyze/golyzemain"
)

func main() {
	os.Exit(golyzemain.Main(os.Args[1:], os.Stdout, os.Stderr, nil))
}
