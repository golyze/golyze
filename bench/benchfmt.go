package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// benchfmt writes a run's samples in the Go benchmark format, one file per
// tool, so benchstat can compare two tools of one run with its own
// statistics instead of the bench reimplementing them. A failed sample is
// left out; report lists it.
func benchfmt(dir string) error {
	f, err := os.Open(filepath.Join(dir, "samples.jsonl"))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	lines := map[string][]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var s Sample
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			return err
		}
		if s.Error != "" {
			continue
		}
		lines[s.Tool] = append(lines[s.Tool], benchLine(s))
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if len(lines) == 0 {
		return fmt.Errorf("%s: no successful samples", dir)
	}
	for tool, ls := range lines {
		out := filepath.Join(dir, tool+".bench.txt")
		if err := os.WriteFile(out, []byte(strings.Join(ls, "\n")+"\n"), 0o644); err != nil {
			return err
		}
		logf("wrote %s", out)
	}
	return nil
}

// benchLine names a sample by scenario, repository and core limit, the
// cells report tables, and gives wall and CPU time as two units.
func benchLine(s Sample) string {
	return fmt.Sprintf("Benchmark%s 1 %d ns/op %d cpu-ns/op", rowName(s),
		int64(math.Round(s.WallSec*1e9)), int64(math.Round((s.UserSec+s.SysSec)*1e9)))
}

// rowName is the name benchstat's output gives the row of a sample.
func rowName(s Sample) string {
	return fmt.Sprintf("%s/repo=%s/procs=%d", camel(s.Scenario), s.Repo, s.Procs)
}

func camel(s string) string {
	parts := strings.Split(s, "-")
	for i, p := range parts {
		if p != "" {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, "")
}
