package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// fetch clones each repo at its pinned commit and downloads its modules, so
// that measurements never touch the network (they run with GOPROXY=off).
func fetch(c *Corpus, w Workdir, repos []Repo) error {
	var failed []string
	for _, r := range repos {
		logf("fetch %s", r.Name)
		if err := fetchOne(c, w, r); err != nil {
			logf("fetch %s: %v", r.Name, err)
			failed = append(failed, r.Name)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("fetch failed for %v", failed)
	}
	return nil
}

func fetchOne(c *Corpus, w Workdir, r Repo) error {
	dir := w.repo(r)
	if err := checkout(dir, r.URL, r.Rev); err != nil {
		return err
	}
	env := c.env(w, r, nil)
	if r.Workspace {
		if _, err := os.Stat(filepath.Join(dir, "go.work")); os.IsNotExist(err) {
			if err := mustRun(dir, env, "go", "work", "init"); err != nil {
				return err
			}
			if err := mustRun(dir, env, "go", "work", "use", "-r", "."); err != nil {
				return err
			}
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "vendor", "modules.txt")); err == nil {
		return nil
	}
	// `go list -deps -test` downloads exactly the modules the run will load,
	// including test-only ones, which `go mod download` alone can miss.
	args := append([]string{"go", "list", "-e", "-deps", "-test", "-f", "{{.ImportPath}}"}, r.patterns(dir)...)
	if _, err := output(dir, env, args...); err != nil {
		return err
	}
	// A repository's own configuration can enable build tags that import
	// modules the default build never loads; with GOPROXY=off those fail.
	return mustRun(dir, env, "go", "mod", "download")
}

func checkout(dir, url, rev string) error {
	if head, err := output(dir, nil, "git", "rev-parse", "HEAD"); err == nil && string(head[:min(len(head), 40)]) == rev {
		return mustRun(dir, nil, "git", "checkout", "--", ".") // undo a leftover edit
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"git", "init", "-q"},
		{"git", "remote", "add", "origin", url},
		{"git", "fetch", "-q", "--depth", "1", "origin", rev},
		{"git", "checkout", "-q", "FETCH_HEAD"},
	} {
		if err := mustRun(dir, nil, args...); err != nil {
			return err
		}
	}
	return nil
}
