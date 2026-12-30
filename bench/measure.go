package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Scenarios. "Cold" is split in two because the Go build cache changes the
// result by an order of magnitude for tools that ask `go list` for export
// data, and which one a product target means is a decision, not a fact.
const (
	scenarioCICold     = "ci-cold"     // empty Go build cache and empty tool cache
	scenarioDevCold    = "dev-cold"    // warm Go build cache, empty tool cache
	scenarioWarm       = "warm"        // rerun with nothing changed
	scenarioEditAppend = "edit-append" // comment appended to a widely imported file
	scenarioEditShift  = "edit-shift"  // line inserted mid-file, shifting later declarations
	// An exported function added to the same file: the package's API
	// changes, so its importers are checked again; a comment changes no
	// API and stops at the edited package.
	scenarioEditAPI = "edit-api"
)

var allScenarios = []string{scenarioCICold, scenarioDevCold, scenarioWarm, scenarioEditAppend, scenarioEditShift, scenarioEditAPI}

// editScenarios maps each edit scenario to the edit it applies.
var editScenarios = map[string]func(src []byte, nonce string) []byte{
	scenarioEditAppend: appendComment,
	scenarioEditShift:  insertMiddle,
	scenarioEditAPI:    addExportedFunc,
}

type Sample struct {
	Repo     string  `json:"repo"`
	Tool     string  `json:"tool"`
	Scenario string  `json:"scenario"`
	Procs    int     `json:"procs"`
	Index    int     `json:"index"`
	WallSec  float64 `json:"wallSec"`
	UserSec  float64 `json:"userSec"`
	SysSec   float64 `json:"sysSec"`
	MaxRSSMB float64 `json:"maxRSSMB"`
	Issues   int     `json:"issues"`
	Error    string  `json:"error,omitempty"`
}

type measureOpts struct {
	scenarios []string
	procs     []int
	samples   int
	golyze    string
	published string // the configuration of publishedScenarios
	out       string
	complete  bool // fail when a scenario or one of its samples failed
}

func measure(c *Corpus, w Workdir, repos []Repo, tools []linter, o measureOpts) error {
	if err := os.MkdirAll(o.out, 0o755); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(o.out, "meta.json"), runMeta(c, w, tools, o)); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(o.out, "samples.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	enc := json.NewEncoder(f)
	var published []linter
	if hasPublished(o.scenarios) {
		if published, err = publishedTools(w, tools, o.published); err != nil {
			return err
		}
	}
	var failed []string
	for _, r := range repos {
		if err := checkFreeSpace(w); err != nil {
			return err
		}
		if err := fetchOne(c, w, r); err != nil {
			return fmt.Errorf("%s: %w", r.Name, err)
		}
		m := repoMeasurer{c: c, w: w, r: r, tools: tools, o: o}
		p := m
		p.tools, p.o.golyze = published, o.published
		if slices.ContainsFunc(tools, func(t linter) bool { return !isGolyze(t) }) {
			defer w.dropGocaches(r) // export data for big repos runs to gigabytes
		}
		// ci-cold empties the Go build cache before every run, so it would
		// never read the export data, which takes longer than its samples.
		if slices.ContainsFunc(o.scenarios, func(sc string) bool { return sc != scenarioCICold }) {
			err = m.warmBuildCache()
		} else {
			err = m.primeTools()
		}
		if err == nil && published != nil {
			err = p.primeTools()
		}
		if err != nil {
			return fmt.Errorf("%s: %w", r.Name, err)
		}
		filled := "" // the configuration that the tool caches are full for
		for _, sc := range o.scenarios {
			for _, procs := range o.procs {
				logf("measure %s %s procs=%d", r.Name, sc, procs)
				run, plain := m, strings.TrimPrefix(sc, publishedPrefix)
				if plain != sc {
					run = p
				}
				samples, err := run.scenario(plain, procs, filled == run.o.golyze)
				filled = run.o.golyze
				if err != nil || plain == scenarioCICold || slices.ContainsFunc(samples, func(s Sample) bool { return s.Error != "" }) {
					filled = ""
				}
				if err != nil {
					// The samples before it look like a complete scenario.
					samples = append(samples, Sample{Repo: r.Name, Procs: procs, Index: len(samples), Error: cmp.Or(firstLine(err.Error()), "stopped")})
				}
				for _, s := range samples {
					s.Scenario = sc
					if err := enc.Encode(s); err != nil {
						return err
					}
					if s.Error != "" {
						failed = append(failed, fmt.Sprintf("%s %s %s sample %d: %s", r.Name, sc, s.Tool, s.Index, s.Error))
					}
				}
				if err != nil {
					logf("measure %s %s: %v", r.Name, sc, err)
				}
			}
		}
	}
	if o.complete && len(failed) > 0 {
		return fmt.Errorf("failed measurements:\n  %s", strings.Join(failed, "\n  "))
	}
	return nil
}

type repoMeasurer struct {
	c     *Corpus
	w     Workdir
	r     Repo
	tools []linter
	o     measureOpts
}

// warmBuildCache fills the shared Go build cache with the export data the
// repo needs and primes the tools, which also warms the OS page cache.
// The OS page cache is not dropped between samples (that needs root on
// macOS), so every scenario here reads source files from memory.
func (m repoMeasurer) warmBuildCache() error {
	if err := m.fillBuildCache(); err != nil {
		return err
	}
	return m.primeTools()
}

func (m repoMeasurer) fillBuildCache() error {
	needed, err := m.needsExportData()
	if err != nil || !needed {
		return err
	}
	args := append([]string{"go", "list", "-e", "-deps", "-test", "-export", "-f", "{{.ImportPath}}"}, m.r.patterns(m.w.repo(m.r))...)
	return mustRun(m.w.repo(m.r), m.c.env(m.w, m.r, map[string]string{"GOPROXY": "off"}), args...)
}

// needsExportData reports whether the runs read what go list -export caches.
// golyze reads no export data, but -export also caches the cgo step, which it
// reads back through go list -compiled: without it go-sqlite3 takes 2.5 times
// as long in dev-cold. Without cgo, the export data takes 10 to 45 seconds and
// changes nothing.
func (m repoMeasurer) needsExportData() (bool, error) {
	if slices.ContainsFunc(m.tools, func(t linter) bool { return !isGolyze(t) }) {
		return true, nil
	}
	pkgs, err := goList(m.c, m.w, m.r)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(pkgs, func(p listedPackage) bool { return !p.Standard && len(p.CgoFiles) > 0 }), nil
}

// primeTools runs every tool once, because the first run of a binary is slower
// than those after it and reads the sources from the disk.
func (m repoMeasurer) primeTools() error {
	for _, t := range m.tools {
		cache := m.w.toolcache(t.name, m.r) + "-prime"
		if err := removeAll(cache); err != nil {
			return err
		}
		if _, err := lint(m.c, m.w, t, m.r, runOpts{golyze: m.o.golyze, cache: cache, gocache: m.w.gocache("warm", m.r)}); err != nil {
			return err
		}
		if err := removeAll(cache); err != nil {
			return err
		}
	}
	return nil
}

// scenario takes the samples of one scenario. With filled, the tool caches are
// those that the scenario before it left, which saves a cold run of every tool.
func (m repoMeasurer) scenario(sc string, procs int, filled bool) (out []Sample, err error) {
	var target string
	var original []byte
	edit := editScenarios[sc]
	if edit != nil {
		// lerr: a new err here would hide the result the deferred restore sets.
		pkgs, lerr := goList(m.c, m.w, m.r)
		if lerr != nil {
			return nil, lerr
		}
		if target, err = editTarget(pkgs); err != nil {
			return nil, err
		}
		if original, err = os.ReadFile(target); err != nil {
			return nil, err
		}
		defer func() {
			if rerr := os.WriteFile(target, original, 0o644); err == nil {
				err = rerr
			}
		}()
	}
	opts := func(t linter, gocache string) runOpts {
		return runOpts{golyze: m.o.golyze, procs: procs, cache: m.w.toolcache(t.name, m.r), gocache: gocache}
	}
	if sc == scenarioWarm || target != "" {
		for _, t := range m.tools {
			if !filled {
				if err := removeAll(m.w.toolcache(t.name, m.r)); err != nil {
					return nil, err
				}
			}
			// Also with filled: an edit restored the file with a new time.
			if _, err := lint(m.c, m.w, t, m.r, opts(t, m.w.gocache("warm", m.r))); err != nil {
				return nil, err
			}
		}
	}
	for i := range m.o.samples {
		for k := range m.tools {
			t := m.tools[(i+k)%len(m.tools)] // rotate so drift does not favor one tool
			gocache := m.w.gocache("warm", m.r)
			switch sc {
			case scenarioCICold:
				gocache = m.w.gocache("cold", m.r)
				if err := removeAll(gocache, m.w.toolcache(t.name, m.r)); err != nil {
					return out, err
				}
			case scenarioDevCold:
				if err := removeAll(m.w.toolcache(t.name, m.r)); err != nil {
					return out, err
				}
			case scenarioEditAppend, scenarioEditShift, scenarioEditAPI:
				if err := os.WriteFile(target, original, 0o644); err != nil {
					return out, err
				}
				// Re-lint the original so the cache matches it, then edit
				// with a fresh nonce so the edited content was never seen.
				if _, err := lint(m.c, m.w, t, m.r, opts(t, gocache)); err != nil {
					return out, err
				}
				nonce := fmt.Sprintf("%d-%d-%s", time.Now().UnixNano(), i, t.name)
				if err := saveFile(target, edit(original, nonce)); err != nil {
					return out, err
				}
			}
			res, err := lint(m.c, m.w, t, m.r, opts(t, gocache))
			s := newSample(m.r, t, sc, i, res, err)
			s.Procs = procs
			out = append(out, s)
		}
	}
	return out, nil
}

func newSample(r Repo, t linter, scenario string, index int, res runResult, err error) Sample {
	s := Sample{
		Repo: r.Name, Tool: t.name, Scenario: scenario, Index: index,
		WallSec: res.Usage.Wall.Seconds(), UserSec: res.Usage.User.Seconds(), SysSec: res.Usage.Sys.Seconds(),
		MaxRSSMB: float64(res.Usage.MaxRSS) / (1 << 20),
	}
	if err != nil {
		s.Error = firstLine(err.Error())
	} else {
		s.Issues = res.Found
	}
	return s
}

type meta struct {
	Started   time.Time         `json:"started"`
	Host      map[string]string `json:"host"`
	Go        string            `json:"go"`
	Env       map[string]string `json:"env"`
	Scenarios []string          `json:"scenarios"`
	Procs     []int             `json:"procs"`
	Samples   int               `json:"samples"`
}

func runMeta(c *Corpus, w Workdir, tools []linter, o measureOpts) meta {
	host := map[string]string{"goos": runtime.GOOS, "goarch": runtime.GOARCH, "cpus": fmt.Sprint(runtime.NumCPU())}
	if b, err := output("", nil, "sysctl", "-n", "machdep.cpu.brand_string"); err == nil {
		host["cpu"] = strings.TrimSpace(string(b))
	} else if b, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for line := range strings.Lines(string(b)) {
			if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == "model name" {
				host["cpu"] = strings.TrimSpace(v)
				break
			}
		}
	}
	if b, err := output("", c.env(w, Repo{}, nil), "go", "version"); err == nil { // the pinned toolchain, not the host go
		host["goVersion"] = strings.TrimSpace(string(b))
	}
	for _, t := range tools {
		arg := "version"
		if t.name == staticcheckTool {
			arg = "-version"
		}
		if b, err := output("", nil, t.bin, arg); err == nil {
			host[t.name] = firstLine(string(b))
		}
	}
	return meta{Started: time.Now().UTC(), Host: host, Go: c.Go, Env: c.Env,
		Scenarios: o.scenarios, Procs: o.procs, Samples: o.samples}
}
