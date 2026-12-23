// Command copies compares the copies in internal/third_party with the latest
// version of their upstreams, and writes what the scheduled check needs to an
// output directory: report.json, see the package scheduled, and
// comparisons.json, the findings to compare. It runs no code of the versions it
// looks at.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/golyze/golyze/internal/scheduled"
	"github.com/golyze/golyze/internal/upstream"
)

func main() {
	out := flag.String("out", "", "the directory to write to")
	untagged := flag.Bool("untagged", false, "look at upstreams without a release, which the check does on Mondays only")
	osv := flag.String("osv", "https://api.osv.dev", "the OSV server")
	flag.Parse()
	if err := run(*out, *osv, *untagged || time.Now().UTC().Weekday() == time.Monday); err != nil {
		fmt.Fprintf(os.Stderr, "copies: %q\n", err.Error()) // one line, whatever upstream wrote
		os.Exit(1)
	}
}

func run(out, osv string, untagged bool) error {
	records, err := upstream.Load(".")
	if err != nil {
		return err
	}
	report, comparisons, err := upstream.CopyCheck{Root: ".", Records: records, OSV: upstream.OSV{URL: osv}, Untagged: untagged}.Run()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	if err := report.Write(filepath.Join(out, "report.json")); err != nil {
		return err
	}
	if comparisons == nil {
		comparisons = []upstream.Comparison{}
	}
	data, err := json.Marshal(comparisons)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "comparisons.json"), append(data, '\n'), 0o644); err != nil {
		return err
	}

	for _, i := range report.Issues {
		fmt.Printf("# %s\n\n%s\n\n", i.Title, i.Body)
	}
	for _, key := range report.Keep {
		fmt.Printf("Not looked at today, because it has no release: %s\n", key)
	}
	for _, f := range report.Failed {
		fmt.Printf("Could not be checked: %s: %s\n", f.Key, scheduled.Code(f.Error))
	}
	return nil
}
