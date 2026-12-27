package main

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// The scenarios that run golyze with the published analyzers of
// bench/published as Go rules. Only golyze has them.
const publishedPrefix = "published-"

var publishedScenarios = []string{publishedPrefix + scenarioDevCold, publishedPrefix + scenarioWarm, publishedPrefix + scenarioEditAppend, publishedPrefix + scenarioEditShift, publishedPrefix + scenarioEditAPI}

// publishedConfig is the configuration of those scenarios, next to the corpus
// file. golyze finds the Go rules beside it.
func publishedConfig(corpusDir string) (string, error) {
	return filepath.Abs(filepath.Join(corpusDir, "published", ".golyze.yaml"))
}

// configs are the configurations of measure without and with the published
// analyzers: the fixed rule set, or golyze:recommended as users have it.
func configs(corpusDir string, recommended bool) (plain, published string, err error) {
	plain = filepath.Join(corpusDir, "golyze-default.yaml")
	published = filepath.Join(corpusDir, "published", ".golyze.yaml")
	if recommended {
		plain = filepath.Join(corpusDir, "golyze-recommended.yaml")
		published = filepath.Join(corpusDir, "published", "recommended.yaml")
	}
	if plain, err = filepath.Abs(plain); err != nil {
		return "", "", err
	}
	published, err = filepath.Abs(published)
	return plain, published, err
}

// publishedTools are the golyzes of tools with the Go rules in them. Each comes
// from the directory that GOLYZE_BENCH_GOLYZE_PUBLISHED names, which
// buildPublished filled, or is built. Running it directly leaves out the start
// of the golyze that would look it up, which the other scenarios measure.
func publishedTools(w Workdir, tools []linter, config string) ([]linter, error) {
	var out []linter
	for _, t := range tools {
		if !isGolyze(t) {
			continue
		}
		env := "GOLYZE_BENCH_" + envName(t.name) + "_PUBLISHED"
		dir := os.Getenv(env)
		if dir == "" {
			dir = filepath.Join(string(w), "published", t.name)
			if err := buildPublished(t.bin, config, dir); err != nil {
				return nil, err
			}
		}
		bin, err := filepath.Abs(filepath.Join(dir, "golyze"))
		if err != nil {
			return nil, err
		}
		if !fileExists(bin) {
			return nil, fmt.Errorf("%s: no file %s", env, bin)
		}
		out = append(out, linter{name: t.name, bin: bin})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("the scenarios %s run golyze only", strings.Join(publishedScenarios, ", "))
	}
	return out, nil
}

// buildPublished has the golyze bin build itself again with the Go rules of
// config, and copies the result to dir. The rules and golyze's dependencies
// come from the module cache of the user, or the network.
func buildPublished(bin, config, dir string) error {
	tmp, err := os.MkdirTemp("", "golyze-bench-published-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	mod, cache := filepath.Join(tmp, "m"), filepath.Join(tmp, "cache")
	if err := os.Mkdir(mod, 0o755); err != nil {
		return err
	}
	for name, content := range map[string]string{"go.mod": "module m\n\ngo 1.25\n", "m.go": "package m\n"} {
		if err := os.WriteFile(filepath.Join(mod, name), []byte(content), 0o644); err != nil {
			return err
		}
	}
	if bin, err = filepath.Abs(bin); err != nil {
		return err
	}
	cmd := exec.Command(bin, "run", "--config", config)
	cmd.Dir = mod
	cmd.Env = append(os.Environ(), "GOLYZE_CACHE="+cache)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("building %s with the rules of %s: %w\n%s", bin, config, err, out)
	}
	var found []string
	err = filepath.WalkDir(cache, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == "info.json" {
			found = append(found, filepath.Dir(path))
		}
		return err
	})
	if err != nil {
		return err
	}
	if len(found) != 1 {
		return fmt.Errorf("%s built %d golyzes with the rules of %s, want one", bin, len(found), config)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// info.json says what golyze's check of the rules' source found.
	for _, name := range []string{"golyze", "info.json"} {
		data, err := os.ReadFile(filepath.Join(found[0], name))
		if err != nil {
			return err
		}
		// Written anew: macOS kills a binary whose file is overwritten.
		to := filepath.Join(dir, name)
		if err := removeAll(to); err != nil {
			return err
		}
		if err := os.WriteFile(to, data, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func hasPublished(scenarios []string) bool {
	return slices.ContainsFunc(scenarios, func(s string) bool { return strings.HasPrefix(s, publishedPrefix) })
}
