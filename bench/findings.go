package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golyze/golyze/internal/upstream/findings"
)

// findingsOpts are what the command findings runs. base and head are
// internal/upstream/compare, built from two commits.
type findingsOpts struct {
	base, head string
	linters    string
	plan       string // what `compare plan` wrote, for the upstream test code
	out        string
	timeout    time.Duration
}

// findingsRun is one directory to lint with both builds.
type findingsRun struct {
	name     string
	linters  string            // separated by commas
	without  map[string]string // why it leaves out some of them
	dir      string
	patterns []string
	env      []string
}

// lintBoth lints the repositories, and the upstream test code of the plan if
// there is one, with every rule of the linters in both builds, and writes one
// findings.Input for each. A run that fails is a result and no error.
func lintBoth(c *Corpus, w Workdir, repos []Repo, o findingsOpts) error {
	if err := os.MkdirAll(o.out, 0o755); err != nil {
		return err
	}
	// Results of an earlier run would count as those of this one.
	if old, err := filepath.Glob(filepath.Join(o.out, "*.json")); err != nil || len(old) > 0 {
		return cmp.Or(err, fmt.Errorf("%s has results already", o.out))
	}
	// A repository that cannot be fetched fails the command, after the others: a
	// run of the command again may get it.
	var unfetched []error
	for _, r := range repos {
		if err := fetchOne(c, w, r); err != nil {
			err = fmt.Errorf("fetch %s: %w", r.Name, err)
			unfetched = append(unfetched, err)
			if err := o.write(findings.Unlinted(r.Name, err.Error())); err != nil {
				return err
			}
			continue
		}
		err := o.lintBoth(findingsRun{
			name: r.Name, linters: o.linters, without: r.Without, dir: w.repo(r), patterns: r.patterns(w.repo(r)),
			env: c.env(w, r, map[string]string{"GOCACHE": w.gocache("warm", r), "GOPROXY": "off"}),
		})
		if err != nil {
			return err
		}
		w.dropGocaches(r)
	}
	if o.plan != "" {
		if err := lintTestCode(c, w, o); err != nil {
			return err
		}
	}
	return errors.Join(unfetched...)
}

// write puts the results in place as a whole: the report of all repositories
// would fail on a file that a job began and could not finish.
func (o findingsOpts) write(in findings.Input) error {
	name := filepath.Join(o.out, url.PathEscape(in.Name)+".json")
	if err := writeJSON(name+".part", in); err != nil {
		return err
	}
	return os.Rename(name+".part", name)
}

func lintTestCode(c *Corpus, w Workdir, o findingsOpts) error {
	var plan struct {
		TestCode []findings.TestCode `json:"testCode"`
	}
	if err := readJSON(filepath.Join(o.plan, "plan.json"), &plan); err != nil {
		return err
	}
	// GOPATH has to be absolute, and the paths of findings are relative to the
	// directory that the system names, without symbolic links.
	root, err := filepath.Abs(o.plan)
	if err != nil {
		return err
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return err
	}
	// Modules are small, and each has two runs at a time already.
	sem := make(chan struct{}, 2)
	errs := make([]error, len(plan.TestCode))
	var wg sync.WaitGroup
	for i, t := range plan.TestCode {
		run := findingsRun{name: t.Name, linters: strings.Join(t.Linters, ","), dir: filepath.Join(root, filepath.FromSlash(t.Dir)), patterns: []string{"./..."}}
		if t.GOPATH != "" {
			run.env = c.env(w, Repo{}, map[string]string{"GO111MODULE": "off", "GOPATH": filepath.Join(root, filepath.FromSlash(t.GOPATH)), "GOPROXY": "off"})
			if err := o.lintBoth(run); err != nil {
				return err
			}
			continue
		}
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			// The archives leave out go.sum.
			env := map[string]string{"GOFLAGS": "-mod=mod"}
			// What cannot be downloaded shows in the runs.
			if _, err := output(run.dir, c.env(w, Repo{}, env), "go", "list", "-e", "-deps", "-test", "./..."); err != nil {
				logf("findings %s: %v", run.name, err)
			}
			env["GOPROXY"] = "off"
			run.env = c.env(w, Repo{}, env)
			errs[i] = o.lintBoth(run)
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

func (o findingsOpts) lintBoth(r findingsRun) error {
	in := findings.Input{Name: r.name}
	var linters []string
	for name := range strings.SplitSeq(r.linters, ",") {
		if why, ok := r.without[name]; ok {
			in.Without = append(in.Without, name+": "+why)
		} else {
			linters = append(linters, name)
		}
	}
	if len(linters) == 0 {
		none := []findings.Run{{Output: &findings.Output{}}, {Output: &findings.Output{}}}
		in.Base, in.Head = none, none
		return o.write(in)
	}
	// Both at once, because much of a run is spent in one thread. A build that
	// failed would fail again, for as long as the limit in the worst case.
	twice := func(rules string) (both findings.Repeat) {
		for range 2 {
			var base, head findings.Run
			var wg sync.WaitGroup
			wg.Go(func() { base = o.lint(o.base, rules, r) })
			wg.Go(func() { head = o.lint(o.head, rules, r) })
			wg.Wait()
			both.Base, both.Head = append(both.Base, base), append(both.Head, head)
			if base.Output == nil || head.Output == nil {
				break
			}
		}
		return both
	}
	first := twice(strings.Join(linters, ","))
	in.Base, in.Head = first.Base, first.Head
	// A finding that comes and goes is often the same by chance in all runs of a
	// build. With all linters a repository can have dozens of them, so a single
	// repetition would still leave some.
	for range 3 {
		changed := in.Changed()
		if len(changed) == 0 || in.Failed() {
			break
		}
		in.Repeats = append(in.Repeats, twice(strings.Join(changed, ",")))
	}
	logf("findings %s: %d and %d, %.1fs and %d MB a run", r.name, count(in.Base), count(in.Head), in.Head[0].Seconds, in.Head[0].MemoryMB)
	return o.write(in)
}

func count(runs []findings.Run) int {
	if out := runs[0].Output; out != nil {
		return len(out.Findings)
	}
	return 0
}

func (o findingsOpts) lint(bin, rules string, r findingsRun) findings.Run {
	var stdout, stderr bytes.Buffer
	u, err := command{
		dir: r.dir, args: append([]string{bin, "lint", "-rules", rules}, r.patterns...), stdout: &stdout, stderr: &stderr, timeout: o.timeout,
		// golyze takes 3GiB for itself. The rules of all linters hold more than that
		// in a large repository, and it would collect garbage most of the time.
		env: slices.Concat(r.env, []string{"GOGC=off", "GOMEMLIMIT=5GiB"}),
	}.run()
	run := findings.Run{Seconds: u.Wall.Seconds(), MemoryMB: u.MaxRSS >> 20}
	var out findings.Output
	switch {
	case err != nil:
		run.Error = err.Error()
	case u.Exit != 0:
		run.Error = fmt.Sprintf("exit %d: %s", u.Exit, errorLines(stderr.String()))
	default:
		if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
			run.Error = "unreadable output: " + err.Error()
			break
		}
		run.Output = &out
	}
	return run
}
