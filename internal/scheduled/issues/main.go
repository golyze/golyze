// Command issues makes the issues of a scheduled check match its report. It
// needs GITHUB_REPOSITORY and GH_TOKEN, with the permission to write issues.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/golyze/golyze/internal/scheduled"
)

func main() {
	report := flag.String("report", "", "the report of the check")
	findings := flag.String("findings", "", "the directory of the findings that the report names")
	flag.Parse()
	if err := run(*report, *findings); err != nil {
		fmt.Fprintf(os.Stderr, "issues: %q\n", err.Error()) // one line, whatever a server answered
		os.Exit(1)
	}
}

func run(report, findings string) error {
	r, err := scheduled.ReadReport(report)
	if err != nil {
		return err
	}
	g, err := scheduled.FromEnv()
	if err != nil {
		return err
	}
	changed := false
	err = g.Sync(r, findings, func(line string) {
		changed = true
		fmt.Println(line)
	})
	if err == nil && !changed {
		fmt.Println("nothing to change")
	}
	return err
}
