package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// compat runs the fixtures under dir: each is a module with its own
// golangci-lint configuration that reproduces a difference once found
// between golyze and golangci-lint. They run through the same comparison as
// a repository's own configuration (see ownDiffAt). The analyzers and golyze
// under the migrated configuration must agree with golangci-lint, with at
// least one issue at the analyzer stage so a fixture cannot pass by reporting
// nothing. The final stage is only printed: it drops excluded issues after
// golyze kept one per line, so it lacks the ones golangci-lint shows in their
// place.
func compat(c *Corpus, w Workdir, dir string, names []string, golyze, gl linter, out io.Writer) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "| Fixture | Analyzers: matched / only golyze / only golangci-lint | Final: matched / only golyze / only golangci-lint | Migrated: matched / only golyze / only golangci-lint |")
	fmt.Fprintln(out, "|---|---|---|---|")
	var failed []string
	for _, e := range entries {
		if !e.IsDir() || len(names) > 0 && !slices.Contains(names, e.Name()) {
			continue
		}
		r := Repo{Name: "compat-" + e.Name()}
		if err := copyTree(filepath.Join(dir, e.Name()), w.repo(r)); err != nil {
			return err
		}
		own := ownConfig(w, r)
		if own == "" {
			return fmt.Errorf("compat %s: no golangci-lint configuration", e.Name())
		}
		oracle := func(config string) (*Report, error) {
			cache, err := tempCache(w.toolcache("golangci-lint", r))
			if err != nil {
				return nil, err
			}
			defer func() { _ = os.RemoveAll(cache) }()
			res, err := lint(c, w, gl, r, runOpts{config: config, cache: cache, gocache: w.gocache("warm", Repo{Name: "compat"})})
			return res.Report, err
		}
		d, err := ownDiffAt(c, w, r, own, golyze, oracle)
		if err != nil {
			logf("compat %s: %v", e.Name(), err)
			fmt.Fprintf(out, "| %s | error | error | error |\n", e.Name())
			failed = append(failed, e.Name())
			continue
		}
		fmt.Fprintf(out, "| %s | %s | %s | %s |\n", e.Name(), d.Analyzers.counts(), d.Final.counts(), d.Migrated.counts())
		onlyGolyze := slices.Concat(d.Analyzers.OnlyGolyze, d.Migrated.OnlyGolyze)
		onlyGolangci := slices.Concat(d.Analyzers.OnlyOracl, d.Migrated.OnlyOracl)
		if d.Analyzers.Matched == 0 || len(onlyGolyze)+len(onlyGolangci) > 0 {
			failed = append(failed, e.Name())
			for _, k := range onlyGolyze {
				logf("compat %s: only golyze: %s:%d %s: %s", e.Name(), k.File, k.Line, k.Linter, k.Text)
			}
			for _, k := range onlyGolangci {
				logf("compat %s: only golangci-lint: %s:%d %s: %s", e.Name(), k.File, k.Line, k.Linter, k.Text)
			}
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("compat: %d fixtures differ: %v", len(failed), failed)
	}
	return nil
}

// copyTree replaces dst with a copy of src.
func copyTree(src, dst string) error {
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(to, b, 0o644)
	})
}
