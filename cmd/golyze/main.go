// Command golyze is a Go linter with which a repository adopts analyzers step by
// step, next to go vet and inside the edit loop of a coding agent.
package main

import (
	"os"

	"github.com/golyze/golyze/golyzemain"
)

func main() {
	os.Exit(golyzemain.Main(os.Args[1:], os.Stdout, os.Stderr, nil))
}
