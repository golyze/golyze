// Command bench fetches the pinned benchmark corpus, checks which repositories
// can be admitted, and measures golyze on them, alone and next to go vet and
// staticcheck. See bench/README.md for the protocol.
package main

import (
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/golyze/golyze/internal/benchpage"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}

const usage = `usage: go run ./bench <command> [flags]

commands:
  fetch     clone repositories and download their modules
  admit     check repositories against the admission rules
  shapes    check that every required input shape has a repository
  measure   time the tools on repositories
  published  build the golyze of -tools with the analyzers of bench/published as Go rules, into the directory -out
  buildtime  time that build for golyze and golyze-base; fails when golyze takes much longer
  report    print Markdown tables for a measure run
  profile   profile golyze on dev-cold with phase timings, what each rule costs, a CPU profile and a trace
  times     print how long each tool took in each repository, for each scenario (needs -run)
  page      put the times of a Bench tools run in -run, whose URL is -url, into -out, the data of docs/benchmarks.md
  stale     check that data against a run of golyze and golyze-base in -run, and write the report for the issue to -out
  cold      print how many times as long golyze takes on dev-cold with the published analyzers, and its peak memory (needs -run)
  gate      time golyze against golyze-base until it is clear in which scenarios golyze got slower
  judge     print the verdict on a gate run and fail when golyze got slower in wall time (needs -run)
  cachecheck  compare golyze runs on a cache from before an edit with fresh runs
  replay    replay recent single-file commits of each repository as edits, timing golyze's cached run and checking it against a fresh one
  latency   print golyze's p50, p95 and maximum on the no-change and edit scenarios (needs -run)
  diff      compare golyze's findings with go vet's and staticcheck's, into the directory -run
  differences  print what diff wrote to -run for the repositories, and write the report for the issue to -out
  versions  compare what go vet or staticcheck finds with two versions of the module with its rules
  typediff  compare golyze's type checking with the compiler's export data
  findings  lint with internal/upstream/compare built from two commits, for its command report
`

func run(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("no command")
	}
	cmd, args := args[0], args[1:]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	corpusPath := fs.String("corpus", "bench/corpus.json", "corpus file")
	workdir := fs.String("workdir", envOr("GOLYZE_BENCH_DIR", ".bench"), "clones, caches, tool builds, and results")
	groups := fs.String("group", "", "comma-separated groups (default: all)")
	names := fs.String("repo", "", "comma-separated repository names")
	shard := fs.String("shard", "", "take only a part of the selected repositories: 2/12 is the second of twelve")
	toolNames := fs.String("tools", "golyze,"+goVetTool+","+staticcheckTool, "tools to measure")
	scenarios := fs.String("scenario", strings.Join(allScenarios, ","), "scenarios to measure; also "+strings.Join(publishedScenarios, ", "))
	procs := fs.String("procs", "0,2", "core limits; 0 means no limit")
	samples := fs.Int("samples", 5, "samples per tool, scenario, and core limit")
	parallel := fs.Int("parallel", 4, "admit: repositories checked at once")
	force := fs.Bool("force", false, "admit: recheck repositories whose inputs did not change")
	runDir := fs.String("run", "", "measure output directory, or the run to report on")
	least := fs.Int("least", 0, "gate: samples of golyze and of golyze-base that every scenario gets at least")
	threshold := fs.Float64("threshold", 0, "gate: smallest slowdown in percent that counts; those under 1 to 2 never do")
	judgeAll := fs.Bool("all", false, "gate: go on after golyze got slower, until it is clear for every scenario")
	export := fs.Bool("export", false, "fetch: also compile what the repositories with cgo need in the Go build cache")
	linterNames := fs.String("linters", "", "findings: run every rule of these")
	complete := fs.Bool("complete", false, "measure: fail when a scenario or one of its samples failed, after measuring the rest")
	recommended := fs.Bool("recommended", false, "measure: run golyze with golyze:recommended instead of the fixed rule set")
	replayCommits := fs.Int("replay-commits", 20, "replay: newest single-file commits replayed per repository")
	replayBase := fs.Bool("replay-base", false, "replay: also time golyze-base (GOLYZE_BENCH_GOLYZE_BASE) on the same edits")
	module := fs.String("module", "", "versions: "+xtoolsModule+" or "+staticcheckModule)
	from := fs.String("from", "", "versions: the version of the module to compare with")
	to := fs.String("to", "", "versions: the version of the module that may find something else")
	out := fs.String("out", "", "versions, differences, page, stale: the JSON file to write; published: the directory to write")
	runURL := fs.String("url", "", "page: the URL of the workflow run")
	withPublished := fs.Bool("published", false, "cachecheck, replay, diff: run golyze with the analyzers of bench/published as Go rules")
	baseBin := fs.String("base", "", "findings: internal/upstream/compare built from the base commit")
	headBin := fs.String("head", "", "findings: internal/upstream/compare built from the head commit")
	planDir := fs.String("plan", "", "findings: what compare plan wrote, to lint its upstream test code too")
	noRepos := fs.Bool("no-repos", false, "findings: lint only the upstream test code")
	timeout := fs.Duration("timeout", 3*time.Minute, "findings: limit for one run")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := loadCorpus(*corpusPath)
	if err != nil {
		return err
	}
	absWork, err := filepath.Abs(*workdir)
	if err != nil {
		return err
	}
	w := Workdir(absWork) // Go rejects a relative GOMODCACHE or GOCACHE
	if cmd != "report" && cmd != "judge" && cmd != "times" && cmd != "cold" && cmd != "page" && cmd != "stale" && cmd != "differences" && cmd != "latency" && cmd != "published" && cmd != "buildtime" {
		if err := useToolchain(c, w); err != nil {
			return err
		}
	}
	corpusDir := filepath.Dir(*corpusPath)
	selected := func() ([]Repo, error) {
		repos, err := c.selectRepos(split(*groups), split(*names))
		if err != nil || *shard == "" {
			return repos, err
		}
		return shardOf(repos, *shard)
	}

	switch cmd {
	case "fetch":
		repos, err := selected()
		if err != nil {
			return err
		}
		if err := fetch(c, w, repos); err != nil || !*export {
			return err
		}
		for _, r := range repos {
			if err := (repoMeasurer{c: c, w: w, r: r}).fillBuildCache(); err != nil {
				return fmt.Errorf("%s: %w", r.Name, err)
			}
		}
		return nil
	case "admit":
		repos, err := selected()
		if err != nil {
			return err
		}
		ts, err := linters(c, w, []string{goVetTool})
		if err != nil {
			return err
		}
		return admit(c, w, repos, ts[0], *force, *parallel)
	case "shapes":
		all := map[string]Admission{}
		if err := readJSON(filepath.Join(w.results(), "admission.json"), &all); err != nil {
			return fmt.Errorf("run admit first: %w", err)
		}
		shapes := map[string]Shape{}
		for _, k := range slices.Sorted(maps.Keys(all)) {
			if a := all[k]; a.Shape != nil && len(a.Problems) == 0 {
				shapes[k] = *a.Shape
			}
		}
		if problems := checkShapes(c, shapes); len(problems) > 0 {
			return fmt.Errorf("shape coverage:\n  %s", strings.Join(problems, "\n  "))
		}
		return nil
	case "measure":
		repos, err := selected()
		if err != nil {
			return err
		}
		ts, err := linters(c, w, split(*toolNames))
		if err != nil {
			return err
		}
		ps, err := ints(split(*procs))
		if err != nil {
			return err
		}
		if err := checkScenarios(split(*scenarios)); err != nil {
			return err
		}
		out := *runDir
		if out == "" {
			out = filepath.Join(w.results(), "measure-"+time.Now().Format("20060102-150405"))
		}
		golyze, published, err := configs(corpusDir, *recommended)
		if err != nil {
			return err
		}
		logf("results in %s", out)
		if err := measure(c, w, repos, ts, measureOpts{scenarios: split(*scenarios), procs: ps, samples: *samples, golyze: golyze, published: published, out: out, complete: *complete}); err != nil {
			return err
		}
		return report(out, os.Stdout)
	case "gate":
		if *runDir == "" {
			return fmt.Errorf("gate needs -run")
		}
		repos, err := selected()
		if err != nil {
			return err
		}
		ts, err := linters(c, w, []string{"golyze", "golyze-base"})
		if err != nil {
			return err
		}
		if err := checkScenarios(split(*scenarios)); err != nil {
			return err
		}
		golyze, published, err := configs(corpusDir, *recommended)
		if err != nil {
			return err
		}
		return gate(c, w, repos, ts, gateOpts{scenarios: split(*scenarios), golyze: golyze, published: published, out: *runDir, least: *least, threshold: *threshold, all: *judgeAll})
	case "published":
		ts, err := linters(c, w, split(*toolNames))
		if err != nil {
			return err
		}
		if len(ts) != 1 || *out == "" {
			return fmt.Errorf("published needs -out and one tool in -tools")
		}
		config, err := publishedConfig(corpusDir)
		if err != nil {
			return err
		}
		return buildPublished(ts[0].bin, config, *out)
	case "buildtime":
		ts, err := linters(c, w, []string{"golyze", "golyze-base"})
		if err != nil {
			return err
		}
		config, err := publishedConfig(corpusDir)
		if err != nil {
			return err
		}
		return buildTimes(ts, config, *samples, os.Stdout)
	case "diff", "differences":
		repos, err := selected()
		if err != nil {
			return err
		}
		known, err := loadKnown(filepath.Join(corpusDir, "differences.yaml"))
		if err != nil {
			return err
		}
		dir := *runDir
		if dir == "" {
			dir = filepath.Join(w.results(), "diff")
		}
		if cmd == "diff" {
			var tools diffTools
			if *withPublished {
				known = nil // it is about the built-in rules
				if tools, err = publishedDiffTools(c, w, corpusDir); err != nil {
					return err
				}
			} else {
				ts, err := linters(c, w, []string{compareTool, staticcheckTool, vetTool})
				if err != nil {
					return err
				}
				tools = diffTools{golyze: ts[0], staticcheck: ts[1], vettool: ts[2]}
			}
			all, err := diffRepos(c, w, repos, tools, dir)
			if err != nil {
				return err
			}
			writeDiffs(os.Stdout, all, known)
			return nil
		}
		if *out == "" {
			return fmt.Errorf("differences needs -out")
		}
		all, err := readDiffs(dir, repos)
		if err != nil {
			return err
		}
		writeDiffs(os.Stdout, all, known)
		return differencesReport(all, known).Write(*out)
	case "findings":
		o := findingsOpts{base: *baseBin, head: *headBin, linters: *linterNames, plan: *planDir, out: *runDir, timeout: *timeout}
		if o.linters == "" || o.out == "" {
			return fmt.Errorf("findings needs -linters and -run")
		}
		// It runs in the repositories.
		for _, bin := range []*string{&o.base, &o.head} {
			if !fileExists(*bin) {
				return fmt.Errorf("findings needs -base and -head, two builds of ./internal/upstream/compare: no file %q", *bin)
			}
			if *bin, err = filepath.Abs(*bin); err != nil {
				return err
			}
		}
		var repos []Repo
		if !*noRepos {
			if repos, err = selected(); err != nil {
				return err
			}
		}
		return lintBoth(c, w, repos, o)
	case "versions":
		if *module == "" || *from == "" || *to == "" || *out == "" {
			return fmt.Errorf("versions needs -module, -from, -to and -out")
		}
		repos, err := selected()
		if err != nil {
			return err
		}
		return writeVersions(c, w, repos, versionsOpts{module: *module, from: *from, to: *to, out: *out})
	case "listcost":
		repos, err := selected()
		if err != nil {
			return err
		}
		return listCost(c, w, repos, 5, os.Stdout)
	case "listdiff":
		repos, err := selected()
		if err != nil {
			return err
		}
		return listDiff(c, w, repos, os.Stdout)
	case "typediff":
		repos, err := selected()
		if err != nil {
			return err
		}
		ts, err := linters(c, w, []string{"golyze"})
		if err != nil {
			return err
		}
		return typeDiff(c, w, repos, ts[0], os.Stdout)
	case "cachecheck":
		repos, err := selected()
		if err != nil {
			return err
		}
		ts, err := linters(c, w, []string{"golyze"})
		if err != nil {
			return err
		}
		golyze, err := filepath.Abs(filepath.Join(corpusDir, "golyze-default.yaml"))
		if err != nil {
			return err
		}
		if *withPublished {
			if golyze, err = publishedConfig(corpusDir); err != nil {
				return err
			}
			if ts, err = publishedTools(w, ts, golyze); err != nil {
				return err
			}
		}
		return cacheCheck(c, w, repos, ts[0], golyze, os.Stdout)
	case "replay":
		repos, err := selected()
		if err != nil {
			return err
		}
		names := []string{"golyze"}
		if *replayBase {
			names = append(names, "golyze-base")
		}
		ts, err := linters(c, w, names)
		if err != nil {
			return err
		}
		golyze, err := filepath.Abs(filepath.Join(corpusDir, "golyze-default.yaml"))
		if err != nil {
			return err
		}
		if *withPublished {
			if golyze, err = publishedConfig(corpusDir); err != nil {
				return err
			}
			if ts, err = publishedTools(w, ts, golyze); err != nil {
				return err
			}
		}
		out := *runDir
		if out == "" {
			out = filepath.Join(w.results(), "replay-"+time.Now().Format("20060102-150405"))
		}
		if out, err = filepath.Abs(out); err != nil {
			return err
		}
		logf("results in %s", out)
		return replay(c, w, repos, ts, replayOpts{commits: *replayCommits, golyze: golyze, out: out}, os.Stdout)
	case "report":
		if *runDir == "" {
			return fmt.Errorf("report needs -run")
		}
		return report(*runDir, os.Stdout)
	case "profile":
		repos, err := selected()
		if err != nil {
			return err
		}
		ts, err := linters(c, w, []string{"golyze"})
		if err != nil {
			return err
		}
		ps, err := ints(split(*procs))
		if err != nil || len(ps) != 1 {
			return fmt.Errorf("profile needs one -procs value")
		}
		scenario := *scenarios
		if scenario == strings.Join(allScenarios, ",") {
			scenario = scenarioDevCold
		}
		if scenario != scenarioDevCold && scenario != scenarioCICold {
			return fmt.Errorf("profile takes -scenario %s or %s", scenarioDevCold, scenarioCICold)
		}
		golyze, err := filepath.Abs(filepath.Join(corpusDir, "golyze-default.yaml"))
		if err != nil {
			return err
		}
		out := *runDir
		if out == "" {
			out = filepath.Join(w.results(), "profile-"+time.Now().Format("20060102-150405"))
		}
		if out, err = filepath.Abs(out); err != nil { // golyze runs in the repository
			return err
		}
		logf("results in %s", out)
		return profile(c, w, repos, ts[0], profileOpts{procs: ps[0], samples: *samples, scenario: scenario, golyze: golyze, out: out})
	case "latency":
		if *runDir == "" {
			return fmt.Errorf("latency needs -run")
		}
		return latencyCmd(*runDir, os.Stdout)
	case "times":
		if *runDir == "" {
			return fmt.Errorf("times needs -run")
		}
		return timesCmd(*runDir, os.Stdout)
	case "page":
		if *runDir == "" || *runURL == "" || *out == "" {
			return fmt.Errorf("page needs -run, -url and -out")
		}
		return updatePage(*runDir, *runURL, *out)
	case "stale":
		if *runDir == "" || *out == "" {
			return fmt.Errorf("stale needs -run and -out")
		}
		repos, err := selected()
		if err != nil {
			return err
		}
		page, err := benchpage.Read(benchpage.File)
		if err != nil {
			return err
		}
		staticcheck, err := requiredVersion("go.mod", staticcheckModule)
		if err != nil {
			return err
		}
		return stale(page, staleOpts{repos: repos, goVersion: c.Go, staticcheck: staticcheck, dir: *runDir, out: *out}, os.Stdout)
	case "cold":
		if *runDir == "" {
			return fmt.Errorf("cold needs -run")
		}
		return coldCmd(*runDir, os.Stdout)
	case "judge":
		if *runDir == "" {
			return fmt.Errorf("judge needs -run")
		}
		slower, err := judgeRun(*runDir, os.Stdout)
		if err != nil {
			return err
		}
		if slower {
			return fmt.Errorf("golyze got slower than golyze-base in wall time")
		}
		return nil
	default:
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("unknown command %q", cmd)
	}
}

func split(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func ints(xs []string) ([]int, error) {
	out := make([]int, len(xs))
	for i, x := range xs {
		n, err := strconv.Atoi(x)
		if err != nil {
			return nil, err
		}
		out[i] = n
	}
	return out, nil
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func checkScenarios(names []string) error {
	for _, s := range names {
		if !slices.Contains(allScenarios, s) && !slices.Contains(publishedScenarios, s) {
			return fmt.Errorf("unknown scenario %q", s)
		}
	}
	return nil
}
