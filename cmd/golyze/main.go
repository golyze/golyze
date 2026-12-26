// Command golyze is a Go linter with which a repository adopts analyzers step by
// step, on the way to a go.vet file and for what such a file leaves out.
package main

import (
	"os"

	"github.com/golyze/golyze/golyzemain"
)

func main() {
	os.Exit(golyzemain.Main(os.Args[1:], os.Stdout, os.Stderr, nil))
}
