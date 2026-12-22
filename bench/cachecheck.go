package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"time"
)

// cacheCheck verifies golyze's cache: for each repository and each edit the
// measured scenarios make, the issues of a run that reuses the cache of the
// unedited tree must equal those of a run with an empty cache.
func cacheCheck(c *Corpus, w Workdir, repos []Repo, golyze linter, golyzeConfig string, out io.Writer) error {
	fmt.Fprintln(out, "| Repo | Edit | Cached run | Issues (cached / fresh) | Result |")
	fmt.Fprintln(out, "|---|---|---|---|---|")
	failed := 0
	for _, r := range repos {
		pkgs, err := goList(c, w, r)
		if err != nil {
			return err
		}
		target, err := editTarget(pkgs)
		if err != nil {
			return err
		}
		original, err := os.ReadFile(target)
		if err != nil {
			return err
		}
		for _, mode := range []string{scenarioEditAppend, scenarioEditShift} {
			warm := filepath.Join(w.results(), "cachecheck", r.Name, "warm")
			fresh := filepath.Join(w.results(), "cachecheck", r.Name, "fresh")
			if err := removeAll(warm, fresh); err != nil {
				return err
			}
			opts := func(cache string) runOpts {
				return runOpts{golyze: golyzeConfig, cache: cache, gocache: w.gocache("warm", r)}
			}
			if _, err := lint(c, w, golyze, r, opts(warm)); err != nil {
				return err
			}
			edit := appendComment
			if mode == scenarioEditShift {
				edit = insertMiddle
			}
			nonce := fmt.Sprintf("cachecheck-%d", time.Now().UnixNano())
			if err := saveFile(target, edit(original, nonce)); err != nil {
				return err
			}
			cached, cerr := lint(c, w, golyze, r, opts(warm))
			ref, ferr := lint(c, w, golyze, r, opts(fresh))
			if err := os.WriteFile(target, original, 0o644); err != nil {
				return err
			}
			if cerr != nil {
				return cerr
			}
			if ferr != nil {
				return ferr
			}
			result := "same"
			if !reflect.DeepEqual(cached.Report.Issues, ref.Report.Issues) {
				result = "**differs**"
				failed++
			}
			fmt.Fprintf(out, "| %s | %s | %s | %d / %d | %s |\n", r.Name, mode, cached.Usage.Wall.Round(time.Millisecond),
				len(cached.Report.Issues), len(ref.Report.Issues), result)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d cached runs differ from fresh ones", failed)
	}
	return nil
}
