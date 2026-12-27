package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/upstream/findings"
)

// lint prints what the rules that names lists find with their default options in
// the packages of the current directory. The name of a linter stands for all of
// its rules. `golyze run` would not do: it shows one finding per line, so that a
// change of one rule can hide or uncover a finding of another.
func lint(names, patterns []string, stdout io.Writer) error {
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	out := findings.Output{Findings: []findings.Finding{}}
	on := map[string]bool{}
	var cfg strings.Builder
	cfg.WriteString("rules:\n")
	for _, name := range names {
		linter, rule, _ := strings.Cut(name, "/")
		l := linters.Get(linter)
		if l == nil {
			return fmt.Errorf("golyze has no linter %q", linter)
		}
		before := len(on)
		for _, c := range l.Checks {
			if c.AlwaysOn || rule != "" && c.Name != rule {
				continue
			}
			on[c.ID()] = true
			out.Rules = append(out.Rules, c.ID())
			fmt.Fprintf(&cfg, "  %s: error\n", c.ID())
		}
		if rule != "" && len(on) == before {
			return fmt.Errorf("golyze has no rule %q", name)
		}
	}
	// In a directory of its own, so that no rule file of the module applies.
	temp, err := os.MkdirTemp("", "golyze-compare-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(temp) }()
	c, err := config.Parse(filepath.Join(temp, ".golyze.yaml"), []byte(cfg.String()), engine.Presets)
	if err != nil {
		return err
	}

	res, err := engine.Run(engine.Options{Dir: dir, Patterns: patterns, Config: c, Configs: config.Every(c), Compare: true, Warn: os.Stderr})
	if err != nil {
		return err
	}
	if err := errors.Join(res.Errors...); err != nil {
		return err
	}
	from := func(file string) string {
		if rel, err := filepath.Rel(dir, file); err == nil {
			file = rel
		}
		return filepath.ToSlash(file)
	}
	for _, is := range res.Issues {
		if on[is.Rule] {
			out.Findings = append(out.Findings, findings.Finding{Rule: is.Rule, File: from(is.Pos.Filename), Line: is.Pos.Line, Text: is.Text})
		}
	}
	for _, f := range res.Untyped {
		out.Untyped = append(out.Untyped, from(f))
	}
	return json.NewEncoder(stdout).Encode(out)
}
