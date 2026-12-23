// Command golangci compares golangci-lint with the revision that golyze was
// reviewed against, and writes report.json, see the package scheduled, to an
// output directory. It reads the code of golangci-lint and runs none of it.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/golyze/golyze/internal/scheduled"
	"github.com/golyze/golyze/internal/upstream"
)

func main() {
	out := flag.String("out", "", "the directory to write to")
	to := flag.String("to", "main", "the version, branch or commit of golangci-lint to look at")
	build := flag.String("build", "", "what bench aligned wrote")
	flag.Parse()
	if err := run(*out, *to, *build); err != nil {
		fmt.Fprintf(os.Stderr, "golangci: %q\n", err.Error()) // one line, whatever golangci-lint has
		os.Exit(1)
	}
}

func run(out, to, build string) error {
	records, err := upstream.Load(".")
	if err != nil {
		return err
	}
	report := upstream.GolangciCheck{Records: records, To: to, Build: build}.Run()
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	if err := report.Write(filepath.Join(out, "report.json")); err != nil {
		return err
	}
	for _, i := range report.Issues {
		fmt.Printf("# %s\n\n%s\n\n", i.Title, i.Body)
	}
	for _, f := range report.Failed {
		fmt.Printf("Could not be checked: %s: %s\n", f.Key, scheduled.Code(f.Error))
	}
	if len(report.Issues)+len(report.Failed) == 0 {
		fmt.Println("golangci-lint changed nothing that is left to settle.")
	}
	return nil
}
