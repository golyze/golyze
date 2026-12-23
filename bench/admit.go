package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Admission is what a repository showed when run under the pinned toolchain.
// A repository joins a group only if it passes the checks that group needs.
type Admission struct {
	Repo     string    `json:"repo"`
	Rev      string    `json:"rev"`
	Key      string    `json:"key"`
	Checked  time.Time `json:"checked"`
	Shape    *Shape    `json:"shape,omitempty"`
	ListErrs []string  `json:"listErrors,omitempty"`
	Fixed    *Outcome  `json:"fixed,omitempty"`
	Own      *Outcome  `json:"own,omitempty"`
	Problems []string  `json:"problems,omitempty"`
}

// Outcome is one golangci-lint run: with the corpus's fixed rule set, or with
// the repository's own configuration.
type Outcome struct {
	Config   string         `json:"config"`
	WallSec  float64        `json:"wallSec"`
	Issues   map[string]int `json:"issues,omitempty"`
	Timings  []string       `json:"timings,omitempty"`
	Error    string         `json:"error,omitempty"`
	TypeErrs []string       `json:"typeErrors,omitempty"`
}

func (o *Outcome) ok() bool { return o != nil && o.Error == "" && len(o.TypeErrs) == 0 }

// admit checks repositories in parallel: it judges correctness, not speed, so
// the wall times it records are only a rough guide for tiering.
func admit(c *Corpus, w Workdir, corpusDir string, repos []Repo, gcl linter, force bool, parallel int) error {
	path := filepath.Join(w.results(), "admission.json")
	all := map[string]Admission{}
	if fileExists(path) {
		if err := readJSON(path, &all); err != nil {
			return err
		}
	}
	fixed, err := filepath.Abs(filepath.Join(corpusDir, "golangci-default.yaml"))
	if err != nil {
		return err
	}
	fixedRules, err := os.ReadFile(fixed)
	if err != nil {
		return err
	}
	var (
		mu       sync.Mutex
		writeErr error
		wg       sync.WaitGroup
		slots    = make(chan struct{}, max(parallel, 1))
	)
	for _, r := range repos {
		key := admissionKey(c, r, fixedRules)
		if prev, ok := all[r.Name]; ok && prev.Key == key && !force {
			continue // nothing the result depends on has changed
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			if err := checkFreeSpace(w); err != nil {
				logf("admit %s: skipped: %v", r.Name, err)
				return
			}
			logf("admit %s", r.Name)
			a := admitOne(c, w, r, gcl, fixed)
			w.dropGocaches(r)
			if !slices.ContainsFunc(a.Problems, isTransient) {
				a.Key = key // a fetch failure (network, disk) must be retried, not remembered
			}
			status := "ok"
			if len(a.Problems) > 0 {
				status = strings.Join(a.Problems, "; ")
			}
			logf("admit %s: %s", r.Name, status)
			mu.Lock()
			defer mu.Unlock()
			all[r.Name] = a
			if err := writeJSON(path, all); err != nil && writeErr == nil {
				writeErr = err
			}
		})
	}
	wg.Wait()
	return writeErr
}

// admissionKey covers every input an admission result depends on, so a rerun
// checks only repositories whose pin, settings, toolchain, or rules changed.
func admissionKey(c *Corpus, r Repo, fixedRules []byte) string {
	b, _ := json.Marshal(struct {
		Repo  Repo
		Go    string
		Env   map[string]string
		Tool  Tool
		Rules []byte
	}{r, c.Go, c.Env, c.Tools["golangci-lint"], fixedRules})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

func admitOne(c *Corpus, w Workdir, r Repo, gcl linter, fixedConfig string) Admission {
	a := Admission{Repo: r.Name, Rev: r.Rev, Checked: time.Now().UTC()}
	if err := fetchOne(c, w, r); err != nil {
		a.Problems = append(a.Problems, "fetch: "+firstLine(err.Error()))
		return a
	}
	if s, err := measureShape(c, w, r); err != nil {
		a.Problems = append(a.Problems, "go list: "+firstLine(err.Error()))
		return a
	} else {
		a.Shape = &s
	}
	pkgs, _ := goList(c, w, r)
	for _, p := range pkgs {
		if p.isVariant() || p.Standard || p.Error == nil {
			continue
		}
		a.ListErrs = append(a.ListErrs, p.ImportPath+": "+firstLine(p.Error.Err))
	}
	if len(a.ListErrs) > 0 {
		a.Problems = append(a.Problems, fmt.Sprintf("go list: %d package errors, first: %s", len(a.ListErrs), a.ListErrs[0]))
	}

	a.Fixed = runOutcome(c, w, r, gcl, fixedConfig)
	if !a.Fixed.ok() {
		a.Problems = append(a.Problems, "fixed rules: "+a.Fixed.summary())
	}
	if own := ownConfig(w, r); own != "" {
		a.Own = runOutcome(c, w, r, gcl, own)
		if !a.Own.ok() {
			a.Problems = append(a.Problems, "own config: "+a.Own.summary())
		}
	} else if slices.ContainsFunc(r.Groups, isDiagGroup) {
		a.Problems = append(a.Problems, "own config: none found")
	}
	return a
}

func runOutcome(c *Corpus, w Workdir, r Repo, gcl linter, config string) *Outcome {
	cache, err := os.MkdirTemp("", "golyze-bench-admit-")
	if err != nil {
		return &Outcome{Config: config, Error: err.Error()}
	}
	defer func() { _ = os.RemoveAll(cache) }()
	o := &Outcome{Config: relTo(w.repo(r), config)}
	res, err := lint(c, w, gcl, r, runOpts{config: config, cache: cache, gocache: w.gocache("warm", r), verbose: true})
	o.WallSec = res.Usage.Wall.Seconds()
	for line := range strings.SplitSeq(res.Stderr, "\n") {
		if strings.Contains(line, " took ") {
			o.Timings = append(o.Timings, strings.TrimSpace(line))
		}
	}
	if err != nil {
		o.Error = firstLine(err.Error())
		return o
	}
	o.Issues = res.Report.byLinter()
	for _, is := range res.Report.Issues {
		if is.FromLinter == "typecheck" {
			o.TypeErrs = append(o.TypeErrs, fmt.Sprintf("%s:%d: %s", is.Pos.Filename, is.Pos.Line, is.Text))
		}
	}
	return o
}

func (o *Outcome) summary() string {
	if o.Error != "" {
		return o.Error
	}
	return fmt.Sprintf("%d type errors, first: %s", len(o.TypeErrs), o.TypeErrs[0])
}

func ownConfig(w Workdir, r Repo) string {
	if r.Config != "" {
		return filepath.Join(w.repo(r), r.Config)
	}
	for _, name := range []string{".golangci.yml", ".golangci.yaml", ".golangci.toml", ".golangci.json"} {
		if p := filepath.Join(w.repo(r), name); fileExists(p) {
			return p
		}
	}
	return ""
}

func isDiagGroup(g string) bool { return strings.HasPrefix(g, "diag") }

func relTo(base, path string) string {
	if rel, err := filepath.Rel(base, path); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return path
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

func isTransient(problem string) bool { return strings.HasPrefix(problem, "fetch: ") }
