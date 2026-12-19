// Command golt-worker runs Go-authored rules and go/analysis analyzers
// on behalf of the golt core. It is a placeholder until the worker
// protocol is designed.
package main

import (
	"flag"
	"fmt"
	"os"
)

const version = "0.0.0"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("golt-worker", version)
		return
	}

	fmt.Fprintln(os.Stderr, "golt-worker: not implemented yet")
	os.Exit(2)
}
