package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
)

// ProfileRun is one profiled run of golyze, with guff's time at the same
// parallelism to read it against.
type ProfileRun struct {
	Repo       string  `json:"repo"`
	Scenario   string  `json:"scenario"`
	Procs      int     `json:"procs"`
	GolyzeWall float64 `json:"golyzeWall"`
	GolyzeCPU  float64 `json:"golyzeCPU"`
	GuffWall   float64 `json:"guffWall"`
	GuffCPU    float64 `json:"guffCPU"`
}

type profileOpts struct {
	procs, samples int
	scenario       string // scenarioDevCold or scenarioCICold
	config, golyze string // golangci-lint and golyze configurations
	out            string
}

// profile runs golyze on dev-cold or ci-cold once per repository with its
// phase and analyzer timings, a CPU profile and an execution trace, each from its own
// run so neither profiler's overhead lands in the other. Times are medians
// of plain runs, golyze and guff alternating.
func profile(c *Corpus, w Workdir, repos []Repo, golyze, guff linter, o profileOpts) error {
	procs, samples, out := o.procs, o.samples, o.out
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	var runs []ProfileRun
	for _, r := range repos {
		if err := fetchOne(c, w, r); err != nil {
			return fmt.Errorf("%s: %w", r.Name, err)
		}
		m := repoMeasurer{c: c, w: w, r: r, tools: []linter{golyze, guff}, o: measureOpts{config: o.config, golyze: o.golyze}}
		gocache := w.gocache("warm", r)
		if o.scenario == scenarioCICold {
			gocache = w.gocache("cold", r)
		} else if err := m.warmBuildCache(); err != nil {
			return fmt.Errorf("%s: %w", r.Name, err)
		}
		opts := func(t linter) runOpts {
			os.RemoveAll(w.toolcache(t.name, r))
			if o.scenario == scenarioCICold {
				os.RemoveAll(gocache)
			}
			return runOpts{config: m.o.config, golyze: m.o.golyze, procs: procs, cache: w.toolcache(t.name, r), gocache: gocache}
		}
		var gw, gc, tw, tc []float64
		for range samples {
			for _, t := range []linter{golyze, guff} {
				res, err := lint(c, w, t, r, opts(t))
				if err != nil {
					return fmt.Errorf("%s %s: %w", r.Name, t.name, err)
				}
				wall, cpu := res.Usage.Wall.Seconds(), (res.Usage.User + res.Usage.Sys).Seconds()
				if t.name == "golyze" {
					gw, gc = append(gw, wall), append(gc, cpu)
				} else {
					tw, tc = append(tw, wall), append(tc, cpu)
				}
			}
		}
		for _, extra := range [][]string{
			{"-v", "-timing", "-cpuprofile", filepath.Join(out, r.Name+".pprof")},
			{"-trace", filepath.Join(out, r.Name+".trace")},
		} {
			cmd := golyze.command(c, w, r, opts(golyze))
			i := slices.Index(cmd.args, "run") + 1
			cmd.args = slices.Concat(cmd.args[:i], extra, cmd.args[i:])
			var stderr bytes.Buffer
			cmd.stdout, cmd.stderr = nil, &stderr
			if _, err := cmd.run(); err != nil {
				return fmt.Errorf("%s: %w", r.Name, err)
			}
			if extra[0] == "-v" {
				if err := os.WriteFile(filepath.Join(out, r.Name+".log"), stderr.Bytes(), 0o644); err != nil {
					return err
				}
			}
		}
		if err := gcTrace(c, w, r, golyze, opts(golyze), filepath.Join(out, r.Name+".gctrace")); err != nil {
			return fmt.Errorf("%s: %w", r.Name, err)
		}
		for _, t := range []linter{golyze, guff} {
			if err := perfStat(c, w, r, t, opts(t), filepath.Join(out, r.Name+"."+t.name+".perf")); err != nil {
				return fmt.Errorf("%s %s: %w", r.Name, t.name, err)
			}
		}
		run := ProfileRun{Repo: r.Name, Scenario: o.scenario, Procs: procs, GolyzeWall: median(gw), GolyzeCPU: median(gc), GuffWall: median(tw), GuffCPU: median(tc)}
		logf("profile %s %s: golyze %.3fs (CPU %.2fs), guff %.3fs (CPU %.2fs)", r.Name, o.scenario, run.GolyzeWall, run.GolyzeCPU, run.GuffWall, run.GuffCPU)
		runs = append(runs, run)
		w.dropGocaches(r)
	}
	return writeJSON(filepath.Join(out, "profile.json"), runs)
}

// gcTrace runs golyze once with the runtime's GC trace on, which tells how
// much of its CPU time the collector takes on this machine.
func gcTrace(c *Corpus, w Workdir, r Repo, golyze linter, o runOpts, path string) error {
	cmd := golyze.command(c, w, r, o)
	cmd.env = append(slices.Clone(cmd.env), "GODEBUG=gctrace=1")
	var stderr bytes.Buffer
	cmd.stdout, cmd.stderr = nil, &stderr
	if _, err := cmd.run(); err != nil {
		return err
	}
	return os.WriteFile(path, stderr.Bytes(), 0o644)
}

// perfEvents are counted for golyze and guff alike, so their CPU time can
// be split into instructions and instructions per cycle.
const perfEvents = "task-clock,cycles,instructions,cache-references,cache-misses,branch-misses"

// perfStat counts perfEvents over one run of the tool and the processes it
// starts, when perf is installed; without it, it does nothing.
func perfStat(c *Corpus, w Workdir, r Repo, t linter, o runOpts, path string) error {
	perf, err := exec.LookPath("perf")
	if err != nil {
		return nil
	}
	cmd := t.command(c, w, r, o)
	cmd.args = slices.Concat([]string{perf, "stat", "-x", ",", "-e", perfEvents, "-o", path, "--"}, cmd.args)
	cmd.stdout, cmd.stderr = nil, nil
	_, err = cmd.run()
	return err
}
