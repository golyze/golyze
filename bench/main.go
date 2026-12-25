// Command bench fetches the pinned benchmark corpus, checks which repositories
// can be admitted, and measures golangci-lint and guff on them. See
// bench/README.md for the protocol.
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
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}

const usage = `usage: go run ./bench <command> [flags]

commands:
  tools     build golangci-lint and guff at the pinned revisions
  fetch     clone repositories and download their modules
  admit     check repositories against the admission rules
  shapes    check that every required input shape has a repository
  measure   time the tools on repositories
  published  build the golyze of -tools with the analyzers of bench/published as Go rules, into the directory -out
  buildtime  time that build for golyze and golyze-base; fails when golyze takes much longer
  report    print Markdown tables for a measure run
  benchfmt  write a measure run's samples for benchstat, one file per tool
  profile   profile golyze on dev-cold with phase timings, what each rule costs, a CPU profile and a trace
  ratios    print golyze's time over guff's and golangci-lint's in a run that measured all three
  judge     read benchstat.csv in a run and fail when golyze got slower in wall time
  slower    read benchstat.csv in a run and print the scenarios in which -repo got slower in wall time, comma-separated
  cachecheck  compare golyze runs on a cache from before an edit with fresh runs
  replay    replay recent single-file commits of each repository as edits, timing golyze's cached run and checking it against a fresh one
  rules     time golyze with 100 pattern rules, one shape of rule at a time, against a run without rules
  goals     print golyze's status against the Goals (needs -run)
  latency   print golyze's p50, p95 and maximum on the no-change and edit scenarios (needs -run)
  diff      compare golyze's diagnostics with golangci-lint's
  versions  compare what golangci-lint finds with two versions of a linter's module, with every rule on
  aligned   check that golangci-lint at the pinned revision builds with golyze's versions of the linters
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
	toolNames := fs.String("tools", "golangci-lint,guff", "tools to measure")
	scenarios := fs.String("scenario", strings.Join(allScenarios, ","), "scenarios to measure; also "+strings.Join(publishedScenarios, ", "))
	procs := fs.String("procs", "0,2", "core limits; 0 means no limit")
	samples := fs.Int("samples", 5, "samples per tool, scenario, and core limit")
	parallel := fs.Int("parallel", 4, "admit: repositories checked at once")
	force := fs.Bool("force", false, "admit: recheck repositories whose inputs did not change")
	runDir := fs.String("run", "", "measure output directory, or the run to report on")
	threshold := fs.Float64("threshold", 3, "judge, slower: smallest change in percent that counts")
	linterNames := fs.String("linters", "", "diff: compare only these linters, each with its default settings; findings: run every rule of these; versions: run these")
	complete := fs.Bool("complete", false, "measure: fail when a scenario or one of its samples failed, after measuring the rest")
	replayCommits := fs.Int("replay-commits", 20, "replay: newest single-file commits replayed per repository")
	replayBase := fs.Bool("replay-base", false, "replay: also time golyze-base (GOLYZE_BENCH_GOLYZE_BASE) on the same edits")
	module := fs.String("module", "", "versions: the linter's module")
	from := fs.String("from", "", "versions: the version of the module to compare with")
	to := fs.String("to", "", "versions: the version of the module that may find something else")
	out := fs.String("out", "", "versions: the JSON file to write; aligned: the file for the error, empty when it builds; published: the directory to write")
	withPublished := fs.Bool("published", false, "cachecheck, replay: run golyze with the analyzers of bench/published as Go rules")
	rulesBase := fs.Bool("rules-base", false, "rules: also compare what the rules find with golyze-base (GOLYZE_BENCH_GOLYZE_BASE)")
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
	if cmd != "report" && cmd != "benchfmt" && cmd != "judge" && cmd != "slower" && cmd != "ratios" && cmd != "goals" && cmd != "latency" && cmd != "published" && cmd != "buildtime" {
		if err := useToolchain(c, w); err != nil {
			return err
		}
	}
	corpusDir := filepath.Dir(*corpusPath)
	selected := func() ([]Repo, error) { return c.selectRepos(split(*groups), split(*names)) }

	switch cmd {
	case "tools":
		return buildTools(c, w)
	case "fetch":
		repos, err := selected()
		if err != nil {
			return err
		}
		return fetch(c, w, repos)
	case "admit":
		repos, err := selected()
		if err != nil {
			return err
		}
		ts, err := linters(c, w, []string{"golangci-lint"})
		if err != nil {
			return err
		}
		return admit(c, w, corpusDir, repos, ts[0], *force, *parallel)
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
		for _, s := range split(*scenarios) {
			if !slices.Contains(allScenarios, s) && !slices.Contains(publishedScenarios, s) {
				return fmt.Errorf("unknown scenario %q", s)
			}
		}
		out := *runDir
		if out == "" {
			out = filepath.Join(w.results(), "measure-"+time.Now().Format("20060102-150405"))
		}
		config, err := filepath.Abs(filepath.Join(corpusDir, "golangci-default.yaml"))
		if err != nil {
			return err
		}
		golyze, err := filepath.Abs(filepath.Join(corpusDir, "golyze-default.yaml"))
		if err != nil {
			return err
		}
		published, err := publishedConfig(corpusDir)
		if err != nil {
			return err
		}
		logf("results in %s", out)
		if err := measure(c, w, repos, ts, measureOpts{scenarios: split(*scenarios), procs: ps, samples: *samples, config: config, golyze: golyze, published: published, out: out, complete: *complete}); err != nil {
			return err
		}
		return report(out, os.Stdout)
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
	case "diff":
		repos, err := selected()
		if err != nil {
			return err
		}
		ts, err := linters(c, w, []string{golyzeHonoring, golangciAligned})
		if err != nil {
			return err
		}
		config, err := filepath.Abs(filepath.Join(corpusDir, "golangci-default.yaml"))
		if err != nil {
			return err
		}
		golyze, err := filepath.Abs(filepath.Join(corpusDir, "golyze-default.yaml"))
		if err != nil {
			return err
		}
		if *linterNames != "" {
			if config, golyze, err = linterConfigs(w, golyze, split(*linterNames)); err != nil {
				return err
			}
		}
		return diffRepos(c, w, repos, ts[0], ts[1], config, golyze, os.Stdout)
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
		if *module == "" || *from == "" || *to == "" || *linterNames == "" || *out == "" {
			return fmt.Errorf("versions needs -module, -from, -to, -linters and -out")
		}
		repos, err := selected()
		if err != nil {
			return err
		}
		config, err := filepath.Abs(filepath.Join(corpusDir, "golangci-all.yaml"))
		if err != nil {
			return err
		}
		return writeVersions(c, w, repos, versionsOpts{module: *module, from: *from, to: *to, linters: split(*linterNames), config: config, out: *out})
	case "aligned":
		if *out == "" {
			return fmt.Errorf("aligned needs -out")
		}
		return writeAligned(c, w, *out)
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
	case "rules":
		repos, err := selected()
		if err != nil {
			return err
		}
		names := []string{"golyze"}
		if *rulesBase {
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
		out := *runDir
		if out == "" {
			out = filepath.Join(w.results(), "rules-"+time.Now().Format("20060102-150405"))
		}
		if out, err = filepath.Abs(out); err != nil {
			return err
		}
		logf("results in %s", out)
		return patternRules(c, w, repos, ts, rulesOpts{samples: *samples, golyze: golyze, out: out}, os.Stdout)
	case "goals":
		if *runDir == "" {
			return fmt.Errorf("goals needs -run (a golyze measure run)")
		}
		base, err := filepath.Glob(filepath.Join(string(w), "results", "baseline-*"))
		if err != nil {
			return err
		}
		return goalsTable(*runDir, base, os.Stdout)
	case "report":
		if *runDir == "" {
			return fmt.Errorf("report needs -run")
		}
		return report(*runDir, os.Stdout)
	case "benchfmt":
		if *runDir == "" {
			return fmt.Errorf("benchfmt needs -run")
		}
		return benchfmt(*runDir)
	case "profile":
		repos, err := selected()
		if err != nil {
			return err
		}
		ts, err := linters(c, w, []string{"golyze", "guff"})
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
		config, err := filepath.Abs(filepath.Join(corpusDir, "golangci-default.yaml"))
		if err != nil {
			return err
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
		return profile(c, w, repos, ts[0], ts[1], profileOpts{procs: ps[0], samples: *samples, scenario: scenario, config: config, golyze: golyze, out: out})
	case "latency":
		if *runDir == "" {
			return fmt.Errorf("latency needs -run")
		}
		return latencyCmd(*runDir, os.Stdout)
	case "ratios":
		if *runDir == "" {
			return fmt.Errorf("ratios needs -run")
		}
		return ratiosCmd(*runDir, os.Stdout)
	case "judge", "slower":
		if *runDir == "" {
			return fmt.Errorf("%s needs -run", cmd)
		}
		f, err := os.Open(filepath.Join(*runDir, "benchstat.csv"))
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		changes, geomeans, err := judge(f, *threshold)
		if err != nil {
			return err
		}
		if cmd == "slower" {
			if *names == "" || strings.Contains(*names, ",") {
				return fmt.Errorf("slower needs one repository in -repo")
			}
			fmt.Println(strings.Join(slowerScenarios(changes, *names), ","))
			return nil
		}
		if err := addAgain(*runDir, changes); err != nil {
			return err
		}
		if writeJudgement(os.Stdout, changes, geomeans, *threshold) {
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
