package main

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/benchpage"
	"github.com/golyze/golyze/internal/scheduled"
)

var (
	releaseVersion     = regexp.MustCompile(`\bv\d+\.\d+\.\d+$`)
	staticcheckVersion = regexp.MustCompile(`\((\d+\.\d+\.\d+)\)$`)
)

// updatePage puts the repositories of a run into the file name, in place of what
// it has for them. The page shows one version of each tool, so repositories
// that were measured with another one are dropped.
func updatePage(dir, url, name string) error {
	walls, failed, err := readWalls(filepath.Join(dir, "samples.jsonl"))
	if err != nil {
		return err
	}
	if len(failed) > 0 {
		return fmt.Errorf("samples of the run failed, so its times are not to be published: %v", failed)
	}
	var next *benchpage.Data
	repos := map[string]benchpage.Repo{}
	for _, repo := range slices.Sorted(maps.Keys(walls)) {
		var m meta
		if err := readJSON(filepath.Join(dir, "meta-"+repo+".json"), &m); err != nil {
			return err
		}
		versions, err := pageVersions(m)
		if err != nil {
			return fmt.Errorf("%s: %w", repo, err)
		}
		if next != nil && !sameVersions(versions, next) {
			return fmt.Errorf("%s was measured with other versions than the repositories before it", repo)
		}
		next = versions
		r := benchpage.Repo{Name: repo, Run: url, Date: m.Started.Format("2006-01-02"), CPU: m.Host["cpu"], Seconds: map[string]map[string][]float64{}}
		for _, c := range benchpage.Columns() {
			if times := walls[repo][c]; len(times) > 0 {
				if r.Seconds[c.Tool] == nil {
					r.Seconds[c.Tool] = map[string][]float64{}
				}
				r.Seconds[c.Tool][c.Scenario] = times
			}
		}
		if missing := r.Missing(); len(missing) > 0 {
			return fmt.Errorf("the run has no times of %s for %v", repo, missing)
		}
		repos[repo] = r
	}
	if next == nil {
		return fmt.Errorf("%s has no samples", dir)
	}
	switch old, err := benchpage.Read(name); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case !sameVersions(old, next):
		logf("dropped the times with golyze %s, Go %s and staticcheck %s", old.Golyze, old.Go, old.Staticcheck)
		for _, r := range old.Repos {
			if _, ok := repos[r.Name]; !ok {
				logf("%s is no longer on the page: the run did not measure it", r.Name)
			}
		}
	default:
		for _, r := range old.Repos {
			if _, ok := repos[r.Name]; !ok {
				repos[r.Name] = r
			}
		}
	}
	for _, repo := range slices.Sorted(maps.Keys(repos)) {
		next.Repos = append(next.Repos, repos[repo])
	}
	return next.Write(name)
}

// pageVersions returns data without repositories, with the versions of a run.
func pageVersions(m meta) (*benchpage.Data, error) {
	golyze := releaseVersion.FindString(m.Host["golyze"])
	if golyze == "" {
		return nil, fmt.Errorf("measured with %q, and the page is about a release: run Bench tools with -f head=<tag>", m.Host["golyze"])
	}
	staticcheck := staticcheckVersion.FindStringSubmatch(m.Host[staticcheckTool])
	if staticcheck == nil {
		return nil, fmt.Errorf("no version of staticcheck in %q", m.Host[staticcheckTool])
	}
	return &benchpage.Data{Golyze: golyze, Go: m.Go, Staticcheck: "v" + staticcheck[1]}, nil
}

func sameVersions(a, b *benchpage.Data) bool {
	return a.Golyze == b.Golyze && a.Go == b.Go && a.Staticcheck == b.Staticcheck
}

// readWalls returns the wall times of a run on all cores by repository, and an
// error for each repository in which a sample failed.
func readWalls(name string) (walls map[string]map[benchpage.Column][]float64, failed map[string]string, err error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	walls, failed = map[string]map[benchpage.Column][]float64{}, map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var s Sample
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			return nil, nil, err
		}
		if s.Procs != 0 {
			continue
		}
		if s.Error != "" {
			failed[s.Repo] = cmp.Or(failed[s.Repo], strings.TrimSpace(s.Tool+" "+s.Scenario)+": "+s.Error)
			continue
		}
		if walls[s.Repo] == nil {
			walls[s.Repo] = map[benchpage.Column][]float64{}
		}
		c := benchpage.Column{Tool: s.Tool, Scenario: s.Scenario}
		walls[s.Repo][c] = append(walls[s.Repo][c], math.Round(s.WallSec*1e4)/1e4)
	}
	return walls, failed, sc.Err()
}

// stalePct is how far, in percent, a time has to have moved since the release on
// docs/benchmarks.md for the page to need a new measurement. Both builds are
// timed on one machine for that. The seconds of the page cannot be compared
// with a later run: the runner's CPU alone moves most of them that far.
const stalePct = 10

const (
	staleKey = "times"
	pageDoc  = "https://github.com/golyze/golyze/blob/main/bench/README.md#update-the-benchmarks-page"
)

type staleOpts struct {
	repos                  []Repo
	goVersion, staticcheck string // those in use now
	dir                    string // a run of golyze and golyze-base, the release on the page
	out                    string
}

// stale writes the report on whether docs/benchmarks.md needs a new measurement.
func stale(page *benchpage.Data, o staleOpts, out io.Writer) error {
	o.repos = slices.DeleteFunc(slices.Clone(o.repos), func(r Repo) bool {
		return !slices.ContainsFunc(page.Repos, func(p benchpage.Repo) bool { return p.Name == r.Name })
	})
	var reasons []string
	if page.Go != o.goVersion {
		reasons = append(reasons, fmt.Sprintf("- The page has the go vet of Go %s, and the corpus is on Go %s.", page.Go, o.goVersion))
	}
	if page.Staticcheck != o.staticcheck {
		reasons = append(reasons, fmt.Sprintf("- The page has staticcheck %s, and golyze has the rules of %s.", page.Staticcheck, o.staticcheck))
	}
	failed, err := unmeasured(o.repos, o.dir)
	if err != nil {
		return err
	}
	if len(failed) < len(o.repos) {
		moved, unconfirmed, err := movedTimes(o.repos, o.dir)
		if err != nil {
			return err
		}
		reasons = append(reasons, moved...)
		for _, u := range unconfirmed {
			if !slices.ContainsFunc(failed, func(f scheduled.Failure) bool { return f.Key == u.Key }) {
				failed = append(failed, u)
			}
		}
	}
	report := &scheduled.Report{
		Check: "benchmarks-page", Subject: "repositories of the benchmarks page", Failed: failed,
		Advice: "look at the measure jobs of the run. [bench/README.md](" + pageDoc + ") says what they compare.",
	}
	switch {
	case len(reasons) > 0:
		body := fmt.Sprintf("The page has the times of golyze %s, and they no longer hold for `main`. [bench/README.md](%s) says how to measure them again.\n\n%s", page.Golyze, pageDoc, strings.Join(reasons, "\n"))
		report.Issues = []scheduled.Issue{{Key: staleKey, Title: "docs/benchmarks.md needs a new measurement", Body: body}}
		fmt.Fprintln(out, body)
	case len(failed) > 0:
		// The time that moved may be in one of them.
		report.Keep = []string{staleKey}
	default:
		fmt.Fprintf(out, "No time has moved by %d%% or more since golyze %s.\n", stalePct, page.Golyze)
	}
	for _, f := range failed {
		fmt.Fprintf(out, "\nNot compared: %s: %s\n", scheduled.Code(f.Key), scheduled.Code(f.Error))
	}
	return report.Write(o.out)
}

// pageScenarios are those that the page has times of golyze for.
func pageScenarios() (out []string) {
	for _, c := range benchpage.Columns() {
		if c.Tool == "golyze" {
			out = append(out, c.Scenario)
		}
	}
	return out
}

// unmeasured lists the repositories without all times of both builds.
func unmeasured(repos []Repo, dir string) ([]scheduled.Failure, error) {
	walls, errs, err := readWalls(filepath.Join(dir, "samples.jsonl"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var out []scheduled.Failure
	for _, r := range repos {
		text := errs[r.Name]
		for _, s := range pageScenarios() {
			for _, tool := range []string{"golyze", "golyze-base"} {
				if len(walls[r.Name][benchpage.Column{Tool: tool, Scenario: s}]) == 0 {
					text = cmp.Or(text, fmt.Sprintf("no times of %s for %s", tool, s))
				}
			}
		}
		if text != "" {
			out = append(out, scheduled.Failure{Key: r.Name, Error: text})
		}
	}
	return out, nil
}

// movedTimes has a line for each time on the page that moved by stalePct. One
// that got slower has to be so in a second measurement, since noise rarely shows
// in both, and is unconfirmed without one.
func movedTimes(repos []Repo, dir string) (moved []string, unconfirmed []scheduled.Failure, err error) {
	f, err := os.Open(filepath.Join(dir, "benchstat.csv"))
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	changes, _, err := judge(f, stalePct)
	if err != nil {
		return nil, nil, err
	}
	if err := addAgain(dir, changes); err != nil {
		return nil, nil, err
	}
	for _, r := range repos {
		for _, s := range pageScenarios() {
			for _, c := range changes {
				if c.Unit != gatingUnit || c.Name != rowName(Sample{Repo: r.Name, Scenario: s}) {
					continue
				}
				switch {
				case c.DeltaPct > 0 && c.AgainPct == nil:
					unconfirmed = append(unconfirmed, scheduled.Failure{Key: r.Name, Error: s + " got slower, and was not measured a second time"})
				case c.DeltaPct < 0 || *c.AgainPct >= stalePct:
					moved = append(moved, fmt.Sprintf("- %s, %s: %+.0f%%", r.Name, s, c.DeltaPct))
				}
			}
		}
	}
	return moved, unconfirmed, nil
}
