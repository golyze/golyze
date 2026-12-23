package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	rulesPerShape = 100
	// The target for pattern rules (docs/design.md, "Goals"), stated for
	// lazygit on 4 CPUs: the time with the rules over the time without them.
	rulesColdBound = 1.5
	rulesTargetOn  = "lazygit"
)

// ruleShape is one way to write a convention as a pattern rule. Its rules
// cycle through the variants, as the conventions of a repository name
// different functions.
type ruleShape struct {
	name     string
	variants []string // the rule file from `pattern` on
}

var bannedCalls = []string{
	"time.Now", "time.Sleep", "fmt.Sprintf", "fmt.Errorf", "errors.New",
	"strings.Contains", "strings.Join", "os.Getenv", "os.Exit", "path/filepath.Join",
}

// callPairs are two calls with any statements between them.
var callPairs = [][2]string{
	{"$x.Lock()", "$x.Unlock()"}, {"$x.RLock()", "$x.RUnlock()"}, {"$x.Add($*_)", "$x.Wait()"},
	{"$x.Helper()", "$_.Run($*_)"}, {"$x.Write($*_)", "$x.Close()"}, {"$x.WriteString($*_)", "$x.WriteString($*_)"},
	{"$x.Run($*_)", "$x.Run($*_)"}, {"$x.Reset($*_)", "$_.Stop()"}, {"fmt.Println($*x)", "os.Exit($*_)"}, {"$x.Set($*_)", "$x.Set($*_)"},
}

// unnamedStatements name no function, so golyze has no index to find where
// they can match and tries every block.
var unnamedStatements = [][]string{
	{"$x = $_", "$*_", "$x = $_"},
	{"$x := $_", "return $x"},
	{"for $_, $x := range $_ { $*_ }", "$*_", "return $x"},
	{"if $x == nil { $*_ }", "$*_", "return $x"},
	{"defer func() { $*_ }()", "$*_", "return $x"},
}

func ruleShapes() []ruleShape {
	call, where, statements, unnamed := ruleShape{name: "call"}, ruleShape{name: "where"}, ruleShape{name: "statements"}, ruleShape{name: "unnamed"}
	for _, f := range bannedCalls {
		call.variants = append(call.variants, fmt.Sprintf("pattern: %s($*x)\n", f[strings.LastIndex(f, "/")+1:]))
		where.variants = append(where.variants, fmt.Sprintf("pattern: $x($*_)\nwhere:\n  x: { object: { in: [%s] } }\n", f))
	}
	for _, p := range callPairs {
		statements.variants = append(statements.variants, fmt.Sprintf("pattern: |\n  %s\n  $*_\n  %s\n", p[0], p[1]))
	}
	for _, s := range unnamedStatements {
		unnamed.variants = append(unnamed.variants, "pattern: |\n  "+strings.Join(s, "\n  ")+"\n")
	}
	return []ruleShape{call, where, statements, unnamed}
}

// writeRules writes a configuration with the shape's rules of the given
// numbers after head, and returns the path of its golyze.yaml.
func (s ruleShape) writeRules(dir, head string, numbers []int) (string, error) {
	rules := filepath.Join(dir, ".golyze", "rules")
	if err := os.MkdirAll(rules, 0o755); err != nil {
		return "", err
	}
	var config strings.Builder
	config.WriteString(head + "rules:\n")
	for _, i := range numbers {
		name := fmt.Sprintf("r%03d", i)
		rule := fmt.Sprintf("message: '%s: {x}'\nhint: Use another.\n%s", name, s.variants[i%len(s.variants)])
		if err := os.WriteFile(filepath.Join(rules, name+".yaml"), []byte(rule), 0o644); err != nil {
			return "", err
		}
		fmt.Fprintf(&config, "  local/%s: shadow\n", name)
	}
	path := filepath.Join(dir, "golyze.yaml")
	return path, os.WriteFile(path, []byte(config.String()), 0o644)
}

// RulesSample is one line of rules/samples.jsonl. Shape is "none" for the
// runs without rules.
type RulesSample struct {
	Repo     string  `json:"repo"`
	Shape    string  `json:"shape"`
	Scenario string  `json:"scenario"`
	Index    int     `json:"index"`
	WallSec  float64 `json:"wallSec"`
	CPUSec   float64 `json:"cpuSec"`
	Issues   int     `json:"issues"`
}

// rulesDiff compares the findings of golyze and golyze-base with one shape.
type rulesDiff struct {
	repo, shape        string
	findings           int // of the rules, in golyze's run
	onlyHead, onlyBase []issueKey
}

type rulesOpts struct {
	samples int
	golyze  string // golyze configuration without rules
	out     string // run directory
}

type rulesConfig struct{ shape, path string }

const noRules = "none"

// patternRules times golyze with 100 pattern rules of each shape against the
// same run without rules. With golyze-base as a second tool, it first
// compares what the rules find in the two.
func patternRules(c *Corpus, w Workdir, repos []Repo, tools []linter, o rulesOpts, out io.Writer) error {
	dir := filepath.Join(o.out, "rules")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// What is timed: all rules of a shape next to the default linters. What
	// is compared: each different rule alone, since golyze reports one issue
	// per line and any other rule could hide a difference.
	timed := []rulesConfig{{noRules, o.golyze}}
	var compared []rulesConfig
	for _, s := range ruleShapes() {
		all := make([]int, rulesPerShape)
		for i := range all {
			all[i] = i
		}
		path, err := s.writeRules(filepath.Join(dir, s.name), fmt.Sprintf("extends:\n  - %q\n", o.golyze), all)
		if err != nil {
			return err
		}
		timed = append(timed, rulesConfig{s.name, path})
		for i := range s.variants {
			path, err := s.writeRules(filepath.Join(dir, fmt.Sprintf("%s-%d", s.name, i)), "", []int{i})
			if err != nil {
				return err
			}
			compared = append(compared, rulesConfig{s.name, path})
		}
	}
	f, err := os.Create(filepath.Join(dir, "samples.jsonl"))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	enc := json.NewEncoder(f)
	var samples []RulesSample
	var diffs []rulesDiff
	for _, r := range repos {
		logf("rules %s", r.Name)
		if err := fetchOne(c, w, r); err != nil {
			return fmt.Errorf("%s: %w", r.Name, err)
		}
		m := repoMeasurer{c: c, w: w, r: r, tools: tools, o: measureOpts{golyze: o.golyze}}
		if err := m.warmBuildCache(); err != nil {
			return fmt.Errorf("%s: %w", r.Name, err)
		}
		if len(tools) > 1 {
			ds, err := m.diffRules(compared)
			if err != nil {
				return fmt.Errorf("%s: %w", r.Name, err)
			}
			diffs = append(diffs, ds...)
		}
		got, err := m.timeRules(timed, o.samples)
		for _, s := range got {
			if err := enc.Encode(s); err != nil {
				return err
			}
		}
		if err != nil {
			return fmt.Errorf("%s: %w", r.Name, err)
		}
		samples = append(samples, got...)
	}
	return writeRulesReport(out, samples, diffs)
}

// runRules runs t with one configuration, on a cache of its own that a cold
// run empties first and leaves filled for the no-change runs.
func (m repoMeasurer) runRules(t linter, cf rulesConfig, cold bool) (runResult, error) {
	cache := m.w.toolcache(t.name, m.r) + "-rules-" + cf.shape
	if cold {
		if err := removeAll(cache); err != nil {
			return runResult{}, err
		}
	}
	res, err := lint(m.c, m.w, t, m.r, runOpts{golyze: cf.path, cache: cache, gocache: m.w.gocache("warm", m.r)})
	if err != nil {
		return res, fmt.Errorf("%s with rules %s: %w", t.name, cf.shape, err)
	}
	return res, nil
}

// diffRules compares what the first two tools find with each configuration,
// and adds the results up per shape.
func (m repoMeasurer) diffRules(configs []rulesConfig) ([]rulesDiff, error) {
	var out []rulesDiff
	for _, cf := range configs {
		if len(out) == 0 || out[len(out)-1].shape != cf.shape {
			out = append(out, rulesDiff{repo: m.r.Name, shape: cf.shape})
		}
		d := &out[len(out)-1]
		var found [2][]issueKey
		for i := range found {
			res, err := m.runRules(m.tools[i], cf, true)
			if err != nil {
				return nil, err
			}
			found[i] = keys(res.Report, m.w.repo(m.r), "")
		}
		head, base := found[0], found[1]
		d.findings += len(head)
		d.onlyHead = append(d.onlyHead, subtract(head, base)...)
		d.onlyBase = append(d.onlyBase, subtract(base, head)...)
	}
	return out, nil
}

func (m repoMeasurer) timeRules(configs []rulesConfig, n int) ([]RulesSample, error) {
	var out []RulesSample
	for _, sc := range []string{scenarioDevCold, scenarioWarm} {
		for i := range n {
			for k := range configs {
				cf := configs[(i+k)%len(configs)] // rotate so drift does not favor one
				res, err := m.runRules(m.tools[0], cf, sc == scenarioDevCold)
				if err != nil {
					return out, err
				}
				out = append(out, RulesSample{
					Repo: m.r.Name, Shape: cf.shape, Scenario: sc, Index: i, Issues: len(res.Report.Issues),
					WallSec: res.Usage.Wall.Seconds(), CPUSec: (res.Usage.User + res.Usage.Sys).Seconds(),
				})
			}
		}
	}
	return out, nil
}

// subtract returns the elements of a that b does not hold, counting repeats.
func subtract(a, b []issueKey) []issueKey {
	n := map[issueKey]int{}
	for _, k := range b {
		n[k]++
	}
	var out []issueKey
	for _, k := range a {
		if n[k]--; n[k] < 0 {
			out = append(out, k)
		}
	}
	return out
}

// writeRulesReport prints the times and the differences in findings, and
// fails on a difference. A ratio is the median over the runs with the same
// index, which ran next to each other.
func writeRulesReport(out io.Writer, samples []RulesSample, diffs []rulesDiff) error {
	type cell struct{ repo, scenario, shape string }
	walls, cpus := map[cell][]float64{}, map[cell][]float64{}
	var cells []cell
	for _, s := range samples {
		c := cell{s.Repo, s.Scenario, s.Shape}
		if walls[c] == nil {
			cells = append(cells, c)
		}
		walls[c], cpus[c] = append(walls[c], s.WallSec), append(cpus[c], s.CPUSec)
	}
	fmt.Fprintf(out, "golyze with %d pattern rules of one shape, against the run without rules next to it.\n\n", rulesPerShape)
	fmt.Fprintln(out, "| Repo | Scenario | Rules | n | Median | p95 | CPU | Over no rules (95% interval) | Target |")
	fmt.Fprintln(out, "|---|---|---|---|---|---|---|---|---|")
	for _, c := range cells {
		ratio, target := "–", "–"
		p95 := percentile(walls[c], 95)
		if c.shape != noRules {
			none := walls[cell{c.repo, c.scenario, noRules}]
			over := make([]float64, len(none))
			for i := range none {
				over[i] = walls[c][i] / none[i]
			}
			lo, hi := medianCI(over)
			ratio = fmt.Sprintf("%.2f (%.2f–%.2f)", median(over), lo, hi)
			switch {
			case c.scenario == scenarioWarm:
				target = fmt.Sprintf("p95 %s %s", dur(latencyBounds[scenarioWarm]), mark(p95 <= latencyBounds[scenarioWarm]))
			case c.repo == rulesTargetOn:
				target = fmt.Sprintf("%.1f %s", rulesColdBound, mark(median(over) <= rulesColdBound))
			}
		}
		fmt.Fprintf(out, "| %s | %s | %s | %d | %s | %s | %s | %s | %s |\n", c.repo, c.scenario, c.shape, len(walls[c]),
			dur(median(walls[c])), dur(p95), dur(median(cpus[c])), ratio, target)
	}
	if len(diffs) == 0 {
		return nil
	}
	fmt.Fprint(out, "\nWhat each different rule finds alone, against golyze-base:\n\n| Repo | Rules | Findings | Only golyze | Only golyze-base |\n|---|---|---|---|---|\n")
	differ := 0
	for _, d := range diffs {
		differ += len(d.onlyHead) + len(d.onlyBase)
		fmt.Fprintf(out, "| %s | %s | %d | %d | %d |\n", d.repo, d.shape, d.findings, len(d.onlyHead), len(d.onlyBase))
	}
	fmt.Fprintln(out)
	list := func(d rulesDiff, tool string, ks []issueKey) {
		for _, k := range ks[:min(5, len(ks))] {
			fmt.Fprintf(out, "- %s, %s, only %s: `%s:%d` %s\n", d.repo, d.shape, tool, k.File, k.Line, firstLine(k.Text))
		}
	}
	for _, d := range diffs {
		list(d, "golyze", d.onlyHead)
		list(d, "golyze-base", d.onlyBase)
	}
	if differ > 0 {
		return fmt.Errorf("%d findings differ from golyze-base's", differ)
	}
	return nil
}

func mark(ok bool) string {
	if ok {
		return "✓"
	}
	return "✗"
}
