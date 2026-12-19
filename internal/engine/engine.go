// Package engine runs one lint: load, type-check, analyze, report.
package engine

import (
	"errors"
	"fmt"
	"go/ast"
	"go/scanner"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"golang.org/x/tools/go/analysis"

	"github.com/wadackel/golt/internal/config"
	"github.com/wadackel/golt/internal/driver"
	"github.com/wadackel/golt/internal/linters"
	"github.com/wadackel/golt/internal/load"
	"github.com/wadackel/golt/internal/report"
	"github.com/wadackel/golt/internal/stdfacts"
)

// Options for one run.
type Options struct {
	Dir      string
	Patterns []string
	Config   *config.Config
	Procs    int
	// Log receives phase timings when non-nil.
	Log io.Writer
	// Timing records time per analyzer (costs a little).
	Timing bool
}

// Result of one run.
type Result struct {
	Issues []report.Issue
	// Errors are failures that stop analysis of some package: type errors
	// in linted code are reported as issues instead.
	Errors []error
}

// ConfigError is a problem in the configuration (exit code 2).
type ConfigError struct{ Err error }

func (e *ConfigError) Error() string { return e.Err.Error() }

// Presets resolves golt's built-in presets.
func Presets(name string) (map[string]config.Rule, error) {
	rest, ok := strings.CutPrefix(name, "golt:")
	if !ok {
		return nil, fmt.Errorf("unknown preset %q", name)
	}
	out := map[string]config.Rule{}
	add := func(l *linters.Linter, all bool) {
		for _, c := range l.Checks {
			if all || c.Default {
				out[c.ID()] = config.Rule{Level: config.Error, Source: name}
			}
		}
	}
	if rest == "recommended" {
		for _, l := range linters.All() {
			if l.Recommended {
				add(l, false)
			}
		}
		return out, nil
	}
	ln, all := strings.CutSuffix(rest, "/all")
	l := linters.Get(ln)
	if l == nil {
		return nil, fmt.Errorf("unknown preset %q", name)
	}
	add(l, all)
	return out, nil
}

// Checks resolves the enabled rules of a configuration and applies their
// options to the linters.
func Checks(c *config.Config) ([]*linters.Check, error) {
	var checks []*linters.Check
	opts := map[*linters.Linter]map[string]map[string]any{}
	for _, id := range c.Enabled() {
		chk, err := linters.Lookup(id)
		if err != nil {
			return nil, &ConfigError{fmt.Errorf("%s%s", err, suggest(id))}
		}
		checks = append(checks, chk)
		if o := c.Rules[id].Options; len(o) > 0 {
			if opts[chk.Linter] == nil {
				opts[chk.Linter] = map[string]map[string]any{}
			}
			opts[chk.Linter][chk.Name] = o
		}
	}
	for l, o := range opts {
		if l.Configure == nil {
			return nil, &ConfigError{fmt.Errorf("linter %s takes no options", l.Name)}
		}
		if err := l.Configure(o); err != nil {
			return nil, &ConfigError{err}
		}
	}
	return checks, nil
}

func suggest(id string) string {
	best, bestD := "", 4
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			if d := distance(id, c.ID()); d < bestD {
				best, bestD = c.ID(), d
			}
		}
	}
	if best == "" {
		return ""
	}
	return fmt.Sprintf(" (did you mean %s?)", best)
}

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

// Run lints.
func Run(o Options) (*Result, error) {
	t0 := time.Now()
	logf := func(format string, args ...any) {
		if o.Log != nil {
			fmt.Fprintf(o.Log, "golt: %6.0fms "+format+"\n", append([]any{float64(time.Since(t0).Microseconds()) / 1000}, args...)...)
		}
	}
	checks, err := Checks(o.Config)
	if err != nil {
		return nil, err
	}
	analyzers := make([]*analysis.Analyzer, 0, len(checks))
	for _, c := range checks {
		analyzers = append(analyzers, c.Analyzer)
	}
	g, err := load.Load(load.Options{Dir: o.Dir, Patterns: o.Patterns, Tests: !o.Config.Ignored(filepath.Join(o.Config.Dir, "x_test.go")), Tags: o.Config.Tags})
	if err != nil {
		return nil, err
	}
	logf("listed %d packages, %d roots", len(g.Packages), len(g.Roots))
	fset := token.NewFileSet()
	sizes := types.SizesFor("gc", goarch())
	dopts := driver.Options{Fset: fset, Sizes: sizes, Procs: o.Procs, Analyzers: analyzers, Timing: o.Timing}
	if os.Getenv("GOLT_STDFACTS") != "off" {
		key := stdfacts.Key(g.Toolchain, g.GoEnv, o.Config.Tags)
		bundle, err := stdfacts.Load(key, driver.FactAnalyzers(analyzers))
		if err != nil {
			return nil, err
		}
		if bundle != nil {
			dopts.Facts = func(p *load.Package) ([]byte, bool) {
				if !p.Standard || p.ForTest != "" {
					return nil, false
				}
				d, ok := bundle.Packages[p.PkgPath]
				return d, ok
			}
		}
		logf("standard library facts %q: %v", key, bundle != nil)
	}
	dr := driver.Run(g, dopts)
	logf("checked %d packages (facts: %v), last at %dms", len(dr.Units), driver.NeedsFacts(analyzers), dr.CheckDone.Milliseconds())
	units := dr.Units
	res := &Result{}
	var issues []report.Issue
	files := map[string]*ast.File{}
	for _, r := range g.Roots {
		u := units[r]
		if u == nil {
			continue
		}
		for _, f := range u.Files {
			files[fset.PositionFor(f.Package, false).Filename] = f
		}
		for _, e := range u.ParseErrors {
			issues = append(issues, report.Issue{Rule: "golt/syntax", Linter: "typecheck", Level: "error", Text: e.Error(), Pos: errPos(e)})
		}
		for _, e := range u.TypeErrors {
			issues = append(issues, report.Issue{Rule: "golt/typecheck", Linter: "typecheck", Level: "error", Text: e.Msg, Pos: e.Fset.Position(e.Pos)})
		}
	}
	logf("analyzed (%d diagnostics)", len(dr.Diagnostics))
	res.Errors = dr.Errors
	for _, d := range dr.Diagnostics {
		chk := linters.ForAnalyzer(d.Analyzer)
		if chk == nil {
			continue
		}
		pos := fset.Position(d.Pos)
		lvl := o.Config.LevelFor(chk.ID(), pos.Filename)
		if lvl == config.Off {
			continue
		}
		order := [3]int{chk.Rank(), d.Seq, 0}
		issues = append(issues, report.Issue{Rule: chk.ID(), Linter: chk.Linter.Name, Level: lvl.String(), Text: chk.Text(d.Message), Pos: pos, Order: order})
		// Related information becomes issues of its own, as golangci-lint
		// prints it, so suppressions and the baseline can address it.
		for i, rel := range d.Related {
			rpos := fset.Position(rel.Pos)
			if rpos.Filename != pos.Filename {
				rpos = pos
			}
			issues = append(issues, report.Issue{Rule: chk.ID(), Linter: chk.Linter.Name, Level: lvl.String(),
				Text: d.Analyzer.Name + "(related information): " + rel.Message, Pos: rpos, Order: [3]int{order[0], order[1], i + 1}})
		}
	}
	kept := issues[:0]
	for _, is := range issues {
		if !o.Config.Ignored(is.Pos.Filename) {
			kept = append(kept, is)
		}
	}
	p := &report.Processor{Generated: report.GeneratedStrict, Nolint: true, UniqByLine: true, Files: files, Fset: fset, Aliases: aliases()}
	res.Issues = p.Process(kept)
	logf("reported %d issues", len(res.Issues))
	if o.Timing && o.Log != nil {
		type at struct {
			name string
			d    time.Duration
		}
		for _, kind := range []string{"root", "dep", "std"} {
			fmt.Fprintf(o.Log, "golt:   %-5s parse %7.1fms  check %7.1fms  analyze %7.1fms\n", kind,
				ms(dr.Spent[[2]string{kind, "parse"}]), ms(dr.Spent[[2]string{kind, "check"}]), ms(dr.Spent[[2]string{kind, "analyze"}]))
		}
		var ts []at
		for a, d := range dr.Time {
			ts = append(ts, at{a.Name, d})
		}
		sort.Slice(ts, func(i, j int) bool { return ts[i].d > ts[j].d })
		for i, t := range ts {
			if i == 15 {
				break
			}
			fmt.Fprintf(o.Log, "golt:   %-24s %8.1fms\n", t.name, float64(t.d.Microseconds())/1000)
		}
	}
	return res, nil
}

// StdFacts computes the facts bundle of the standard library for the build
// the go command in dir describes, with every analyzer golt has.
func StdFacts(dir string) (*stdfacts.Bundle, error) {
	g, err := load.Load(load.Options{Dir: dir, Patterns: []string{"std"}})
	if err != nil {
		return nil, err
	}
	key := stdfacts.Key(g.Toolchain, g.GoEnv, nil)
	if key == "" {
		return nil, fmt.Errorf("this build cannot have a standard library bundle (toolchain %q, env %v)", g.Toolchain, g.GoEnv)
	}
	var analyzers []*analysis.Analyzer
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			analyzers = append(analyzers, c.Analyzer)
		}
	}
	facts := driver.FactAnalyzers(analyzers)
	dr := driver.Run(g, driver.Options{
		Fset:        token.NewFileSet(),
		Sizes:       types.SizesFor("gc", g.GoEnv["GOARCH"]),
		Analyzers:   facts,
		FactsOnly:   true,
		ExportFacts: true,
	})
	// Analyzer failures are not errors here: on a package with type errors
	// (cgo packages with a faked `import "C"`) a run as a dependency fails
	// the same way and keeps the facts exported until then, and so does
	// the bundle.
	b := &stdfacts.Bundle{Key: key, Flags: stdfacts.Flags(facts), Packages: map[string][]byte{}}
	for _, p := range g.Packages {
		if !p.Standard {
			continue
		}
		u := dr.Units[p]
		if u == nil || u.Types == nil {
			continue
		}
		b.Packages[p.PkgPath] = dr.Facts[p]
	}
	return b, nil
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func aliases() map[string]string {
	m := map[string]string{}
	for _, l := range linters.All() {
		for _, a := range l.Aliases {
			m[a] = l.Name
		}
	}
	return m
}

func errPos(err error) token.Position {
	var list scanner.ErrorList
	if errors.As(err, &list) && len(list) > 0 {
		return list[0].Pos
	}
	return token.Position{}
}

func goarch() string {
	if a := os.Getenv("GOARCH"); a != "" {
		return a
	}
	return runtime.GOARCH
}
