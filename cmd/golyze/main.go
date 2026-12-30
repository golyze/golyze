// Command golyze is a Go linter for AI coding agents, with which a repository
// adopts analyzers gradually and then moves them into go test.
package main

import (
	"os"

	"github.com/golyze/golyze/golyzemain"
)

func main() {
	if len(os.Args) == 0 {
		os.Exit(2)
	}
	os.Exit(golyzemain.Main(os.Args[1:], os.Stdout, os.Stderr, nil))
}
