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
	Vet      *Outcome  `json:"vet,omitempty"`
	Problems []string  `json:"problems,omitempty"`
}

// Outcome is one run of go vet, which fails when a package does not compile.
type Outcome struct {
	WallSec float64 `json:"wallSec"`
	Issues  int     `json:"issues"`
	Error   string  `json:"error,omitempty"`
}

// admit checks repositories in parallel: it judges correctness, not speed, so
// the wall times it records are only a rough guide for tiering.
func admit(c *Corpus, w Workdir, repos []Repo, vet linter, force bool, parallel int) error {
	path := filepath.Join(w.results(), "admission.json")
	all := map[string]Admission{}
	if fileExists(path) {
		if err := readJSON(path, &all); err != nil {
			return err
		}
	}
	var (
		mu       sync.Mutex
		writeErr error
		wg       sync.WaitGroup
		slots    = make(chan struct{}, max(parallel, 1))
	)
	for _, r := range repos {
		key := admissionKey(c, r)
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
			a := admitOne(c, w, r, vet)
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
// checks only repositories whose pin, settings, or toolchain changed.
func admissionKey(c *Corpus, r Repo) string {
	b, _ := json.Marshal(struct {
		Repo Repo
		Go   string
		Env  map[string]string
	}{r, c.Go, c.Env})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

func admitOne(c *Corpus, w Workdir, r Repo, vet linter) Admission {
	a := Admission{Repo: r.Name, Rev: r.Rev, Checked: time.Now().UTC()}
	if err := fetchOne(c, w, r); err != nil {
		a.Problems = append(a.Problems, "fetch: "+firstLine(err.Error()))
		return a
	}
	shape, err := measureShape(c, w, r)
	if err != nil {
		a.Problems = append(a.Problems, "go list: "+firstLine(err.Error()))
		return a
	}
	a.Shape = &shape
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

	a.Vet = runOutcome(c, w, r, vet)
	if a.Vet.Error != "" {
		a.Problems = append(a.Problems, a.Vet.Error)
	}
	return a
}

func runOutcome(c *Corpus, w Workdir, r Repo, vet linter) *Outcome {
	cache, err := os.MkdirTemp("", "golyze-bench-admit-")
	if err != nil {
		return &Outcome{Error: err.Error()}
	}
	defer func() { _ = os.RemoveAll(cache) }()
	res, err := lint(c, w, vet, r, runOpts{cache: cache, gocache: w.gocache("warm", r)})
	o := &Outcome{WallSec: res.Usage.Wall.Seconds(), Issues: res.Found}
	if err != nil {
		// go vet names the package on the first line and the error below it.
		o.Error = strings.Join(strings.Fields(firstLines(err.Error(), 3)), " ")
	}
	return o
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

func isTransient(problem string) bool { return strings.HasPrefix(problem, "fetch: ") }
