package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"time"
)

type typeDiffResult struct {
	Packages   int
	Compared   int
	Objects    int
	TypeErrors []string
	APIDiffs   []string
}

// typeDiff runs `golyze internal-typediff` on each repository, tests
// included, with cgo on whatever the repository sets: golyze type-checks
// cgo packages from the files cgo generates, the path most likely to
// differ from the compiler. It prints how golyze's type checking compares
// with the compiler's export data.
func typeDiff(c *Corpus, w Workdir, repos []Repo, golyze linter, out io.Writer) error {
	fmt.Fprintln(out, "| Repo | Packages | API compared | Exported objects | Type errors | API differences |")
	fmt.Fprintln(out, "|---|---|---|---|---|---|")
	var t typeDiffResult
	for _, r := range repos {
		var stdout, stderr bytes.Buffer
		cmd := command{
			dir:    w.repo(r),
			env:    c.env(w, r, map[string]string{"GOCACHE": w.gocache("typediff", r), "GOPROXY": "off", "CGO_ENABLED": "1"}),
			args:   append([]string{golyze.bin, "internal-typediff"}, r.patterns(w.repo(r))...),
			stdout: &stdout, stderr: &stderr, timeout: 30 * time.Minute,
		}
		_, runErr := cmd.run()
		var res typeDiffResult
		if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
			return fmt.Errorf("%s: %v (%v): %s", r.Name, err, runErr, stderr.String())
		}
		if err := writeJSON(filepath.Join(w.results(), "typediff", r.Name+".json"), res); err != nil {
			return err
		}
		fmt.Fprintf(out, "| %s | %d | %d | %d | %d | %d |\n", r.Name, res.Packages, res.Compared, res.Objects, len(res.TypeErrors), len(res.APIDiffs))
		t.Packages, t.Compared, t.Objects = t.Packages+res.Packages, t.Compared+res.Compared, t.Objects+res.Objects
		t.TypeErrors = append(t.TypeErrors, res.TypeErrors...)
		t.APIDiffs = append(t.APIDiffs, res.APIDiffs...)
		logf("typediff %s: %d packages, %d type errors, %d API differences", r.Name, res.Packages, len(res.TypeErrors), len(res.APIDiffs))
	}
	fmt.Fprintf(out, "| **total** | %d | %d | %d | %d | %d |\n", t.Packages, t.Compared, t.Objects, len(t.TypeErrors), len(t.APIDiffs))
	return nil
}
