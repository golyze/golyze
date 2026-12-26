package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Corpus is the single file that pins everything a benchmark run depends on.
type Corpus struct {
	Go       string            `json:"go"`
	Env      map[string]string `json:"env"`
	Shapes   []ShapeRule       `json:"shapes"`
	Repos    []Repo            `json:"repos"`
	Excluded []Exclusion       `json:"excluded"`

	goroot string // the pinned toolchain, resolved by useToolchain
}

type Repo struct {
	Name      string            `json:"name"`
	URL       string            `json:"url"`
	Rev       string            `json:"rev"`
	Groups    []string          `json:"groups"`
	Reason    string            `json:"reason"`
	Packages  []string          `json:"packages,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	Workspace bool              `json:"workspace,omitempty"`
	// AllModules lints every module go.work uses in one run. In workspace
	// mode ./... still matches only the module in the current directory.
	AllModules bool `json:"allModules,omitempty"`
	// Without are linters that fail in the repository, and why. The command
	// findings leaves them out there.
	Without map[string]string `json:"without,omitempty"`
}

type Exclusion struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Rev    string `json:"rev"`
	Reason string `json:"reason"`
}

// ShapeRule requires at least one repository of Group to reach Min on Metric.
type ShapeRule struct {
	Name   string `json:"name"`
	Metric string `json:"metric"`
	Min    int    `json:"min"`
	Group  string `json:"group"`
}

// patterns returns the package patterns for the clone in dir.
func (r Repo) patterns(dir string) []string {
	if len(r.Packages) > 0 {
		return r.Packages
	}
	if r.AllModules {
		if uses, err := workUses(filepath.Join(dir, "go.work")); err == nil && len(uses) > 0 {
			out := make([]string, len(uses))
			for i, u := range uses {
				out[i] = strings.TrimSuffix(u, "/") + "/..."
			}
			return out
		}
	}
	return []string{"./..."}
}

// workUses reads the directories of the use directives in a go.work file,
// in both the single-line and the block form.
func workUses(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var uses []string
	inBlock := false
	for line := range strings.SplitSeq(string(b), "\n") {
		line, _, _ = strings.Cut(line, "//")
		line = strings.TrimSpace(line)
		switch {
		case inBlock && line == ")":
			inBlock = false
		case inBlock && line != "":
			uses = append(uses, strings.Trim(line, "\""))
		case line == "use (":
			inBlock = true
		case strings.HasPrefix(line, "use "):
			uses = append(uses, strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "use ")), "\""))
		}
	}
	return uses, nil
}

func (r Repo) in(group string) bool { return slices.Contains(r.Groups, group) }

func loadCorpus(path string) (*Corpus, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Corpus
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	seen := map[string]bool{}
	for _, r := range c.Repos {
		if seen[r.Name] {
			return nil, fmt.Errorf("%s: duplicate repo %q", path, r.Name)
		}
		seen[r.Name] = true
		if len(r.Rev) != 40 {
			return nil, fmt.Errorf("%s: repo %q: rev must be a full commit SHA", path, r.Name)
		}
		if r.Reason == "" {
			return nil, fmt.Errorf("%s: repo %q: every repo needs a reason", path, r.Name)
		}
	}
	return &c, nil
}

// selectRepos keeps repos in any of groups (all when empty) and, when names is
// non-empty, only those names. An unknown name is an error so a typo cannot
// silently measure nothing.
func (c *Corpus) selectRepos(groups, names []string) ([]Repo, error) {
	var out []Repo
	for _, r := range c.Repos {
		if len(groups) > 0 && !slices.ContainsFunc(groups, r.in) {
			continue
		}
		if len(names) > 0 && !slices.Contains(names, r.Name) {
			continue
		}
		out = append(out, r)
	}
	for _, n := range names {
		if !slices.ContainsFunc(c.Repos, func(r Repo) bool { return r.Name == n }) {
			return nil, fmt.Errorf("unknown repo %q", n)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no repo matches groups %v names %v", groups, names)
	}
	return out, nil
}

// Workdir holds clones, caches, tool builds, and results. It lives outside
// version control; the leading dot keeps the go command from walking into it.
type Workdir string

func (w Workdir) repo(r Repo) string     { return filepath.Join(string(w), "repos", r.Name) }
func (w Workdir) bin(name string) string { return filepath.Join(string(w), "bin", name) }
func (w Workdir) modcache() string       { return filepath.Join(string(w), "gomodcache") }

// gocache is a Go build cache per repository. A cache shared across the
// corpus held the export data of every repository at once and grew past
// 140 GB, so each repository gets its own, removed when it is done.
func (w Workdir) gocache(kind string, r Repo) string {
	return filepath.Join(string(w), "gocache", kind, r.Name)
}

func (w Workdir) dropGocaches(r Repo) {
	for _, kind := range []string{"warm", "cold"} {
		_ = os.RemoveAll(w.gocache(kind, r))
	}
}

// removeAll empties the caches a measurement must start without: one left
// behind would turn a cold run into a warm one.
func removeAll(paths ...string) error {
	for _, p := range paths {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	return nil
}

func (w Workdir) toolcache(tool string, r Repo) string {
	return filepath.Join(string(w), "toolcache", tool, r.Name)
}
func (w Workdir) results() string { return filepath.Join(string(w), "results") }

// env builds a child environment: the caller's environment minus every Go and
// tool variable the corpus controls, then the corpus, repo, and extra values.
func (c *Corpus) env(w Workdir, r Repo, extra map[string]string) []string {
	controlled := map[string]bool{}
	merged := map[string]string{
		"GOMODCACHE":  w.modcache(),
		"GOTOOLCHAIN": "local", // useToolchain puts the pinned Go first on PATH
		"GOFLAGS":     "",
		"GOWORK":      "off",
		"GOCACHE":     w.gocache("warm", r),
	}
	if r.Workspace {
		merged["GOWORK"] = filepath.Join(w.repo(r), "go.work")
	}
	maps.Copy(merged, c.Env)
	maps.Copy(merged, r.Env)
	maps.Copy(merged, extra)
	if c.goroot != "" {
		merged["PATH"] = filepath.Join(c.goroot, "bin") + string(os.PathListSeparator) + os.Getenv("PATH")
		merged["GOROOT"] = c.goroot // an inherited GOROOT (mise sets one) would override the toolchain
	}
	for k := range merged {
		controlled[k] = true
	}
	for _, k := range []string{"GOCACHE", "STATICCHECK_CACHE", "GOMAXPROCS", "GOROOT", "GOOS", "GOARCH", "CGO_ENABLED", "GOPROXY"} {
		controlled[k] = true
	}
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !controlled[k] {
			out = append(out, kv)
		}
	}
	for k, v := range merged {
		out = append(out, k+"="+v)
	}
	slices.Sort(out)
	return out
}

// shardOf returns part i of n, written "i/n", counted from 1. Neighbors in the
// corpus, which are often of similar size, go to different parts.
func shardOf(repos []Repo, shard string) ([]Repo, error) {
	var i, n int
	if _, err := fmt.Sscanf(shard, "%d/%d", &i, &n); err != nil || i < 1 || i > n {
		return nil, fmt.Errorf("-shard %q: want a part such as 2/12", shard)
	}
	var out []Repo
	for j := i - 1; j < len(repos); j += n {
		out = append(out, repos[j])
	}
	return out, nil
}
