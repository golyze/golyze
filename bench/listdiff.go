package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/pprof"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/load"
)

// listEnv is one build configuration the own lister is compared under.
type listEnv struct {
	goos, goarch, cgo string
	tags              []string
}

func (e listEnv) String() string {
	s := e.goos + "/" + e.goarch + " cgo" + e.cgo
	if len(e.tags) > 0 {
		s += " tags=" + strings.Join(e.tags, ",")
	}
	return s
}

var listEnvs = []listEnv{
	{"linux", "amd64", "0", nil},
	{"linux", "amd64", "1", nil},
	{"darwin", "arm64", "1", nil},
	{"windows", "amd64", "0", nil},
	{"linux", "amd64", "0", []string{"integration"}},
}

// listDiff compares golyze's own package lister with `go list` on each
// repository under each of listEnvs, and writes the differences.
func listDiff(c *Corpus, w Workdir, repos []Repo, out io.Writer) error {
	fmt.Fprintln(out, "| Repo | Configuration | Packages | Result |")
	fmt.Fprintln(out, "|---|---|---|---|")
	var bad int
	for _, r := range repos {
		for _, e := range listEnvs {
			env := c.env(w, r, map[string]string{
				"GOCACHE": w.gocache("warm", r), "GOPROXY": "off",
				"GOOS": e.goos, "GOARCH": e.goarch, "CGO_ENABLED": e.cgo,
			})
			// The comparison runs go in this process, which finds go on
			// its own PATH, not on the one in env.
			for _, kv := range env {
				if v, ok := strings.CutPrefix(kv, "PATH="); ok {
					if err := os.Setenv("PATH", v); err != nil {
						return err
					}
				}
			}
			d, err := load.CompareListings(load.Options{Dir: w.repo(r), Patterns: r.patterns(w.repo(r)), Tests: true, Tags: e.tags, Env: env})
			if err != nil {
				bad++
				fmt.Fprintf(out, "| %s | %s | - | error: %s |\n", r.Name, e, strings.ReplaceAll(err.Error(), "\n", " "))
				logf("listdiff %s %s: %v", r.Name, e, err)
				continue
			}
			res := "same"
			switch {
			case d.Fallback != "":
				res = "fallback: " + d.Fallback
			case !d.Same():
				bad++
				res = fmt.Sprintf("**%d missing, %d extra, %d fields, %d order**", len(d.Missing), len(d.Extra), len(d.Fields), len(d.Order))
			}
			fmt.Fprintf(out, "| %s | %s | %d | %s |\n", r.Name, e, d.Packages, res)
			if err := writeJSON(filepath.Join(w.results(), "listdiff", r.Name, strings.NewReplacer("/", "-", " ", "_", "=", "-", ",", "-").Replace(e.String())+".json"), d); err != nil {
				return err
			}
			logf("listdiff %s %s: %s", r.Name, e, res)
		}
	}
	if bad > 0 {
		return fmt.Errorf("%d listings differ", bad)
	}
	return nil
}

// listCost measures, for each repository under the bench's configuration,
// the CPU of go list and of the own lister, runs times each, one at a
// time, and prints the medians.
func listCost(c *Corpus, w Workdir, repos []Repo, runs int, out io.Writer) error {
	fmt.Fprintln(out, "| Repo | go list CPU | own CPU | own / go list | go list wall | own wall | Result |")
	fmt.Fprintln(out, "|---|---|---|---|---|---|---|")
	for _, r := range repos {
		env := c.env(w, r, map[string]string{"GOCACHE": w.gocache("warm", r), "GOPROXY": "off"})
		for _, kv := range env {
			if v, ok := strings.CutPrefix(kv, "PATH="); ok {
				if err := os.Setenv("PATH", v); err != nil {
					return err
				}
			}
		}
		o := load.Options{Dir: w.repo(r), Patterns: r.patterns(w.repo(r)), Tests: true, Env: env}
		var gc, oc, gw, ow []float64
		res := "own"
		for i := range runs {
			if prof := os.Getenv("LISTCOST_PROF"); prof != "" && i == runs-1 {
				f, err := os.Create(prof + "-" + r.Name + ".pprof")
				if err != nil {
					return err
				}
				if err := pprof.StartCPUProfile(f); err != nil {
					return err
				}
			}
			g, own, err := load.MeasureListers(o)
			pprof.StopCPUProfile()
			if err != nil {
				return fmt.Errorf("%s: %w", r.Name, err)
			}
			if own.Fallback != "" {
				res = "fallback: " + own.Fallback
			}
			gc, oc = append(gc, g.CPU.Seconds()), append(oc, own.CPU.Seconds())
			gw, ow = append(gw, g.Wall.Seconds()), append(ow, own.Wall.Seconds())
		}
		mg, mo := medianOf(gc), medianOf(oc)
		fmt.Fprintf(out, "| %s | %.3f | %.3f | %.2f | %.3f | %.3f | %s |\n", r.Name, mg, mo, mo/mg, medianOf(gw), medianOf(ow), res)
	}
	return nil
}

func medianOf(xs []float64) float64 {
	s := slices.Clone(xs)
	slices.Sort(s)
	return s[len(s)/2]
}
