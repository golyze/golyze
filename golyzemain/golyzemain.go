// Package golyzemain is golyze's command as a library, so that a build of golyze
// can carry a repository's Go rules: golyze generates a main package that
// calls Main with the rule modules' analyzers, builds it once per
// combination of rule modules, and runs it in its own place.
package golyzemain

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/cli"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/memory"
	"github.com/golyze/golyze/internal/memory/initgc"
	"github.com/golyze/golyze/internal/worker"
)

// Main runs golyze with args and returns the exit code. goRules are the
// analyzers of the repository's Go rules; golyze's own command passes none.
// Without them, a configuration that enables Go rules makes Main replace the
// process with the golyze that has them; Main then does not return. A rule
// module that analysis.Validate refuses ends Main with exit code 2.
func Main(args []string, stdout, stderr io.Writer, goRules []*analysis.Analyzer) int {
	if cli.IsServer(args) || !tuneGC() {
		initgc.End()
	}
	worker.KeepHeld()
	stdout = worker.Stdout(stdout)
	if err := validateRules(goRules); err != nil {
		cli.PrintError(stderr, err)
		return 2
	}
	engine.GoRules = goRules
	return cli.Main(args, stdout, stderr)
}

// RuleModules tells golyze that it is built with rule modules, and how many of
// the analyzers given to Main come from each, in the order golyze named their
// directories. The modules can list no analyzer, where a golyze that takes
// itself for one without Go rules would build another, and so on.
func RuleModules(analyzers ...int) {
	exe, _ := os.Executable()
	info := worker.InfoOf(exe)
	engine.IsWorker, engine.GoRuleCounts = true, analyzers
	engine.GoRulesHeld, engine.GoRulesFollow, engine.GoRuleModules = info.Held, info.Follows, info.RuleDirs
	engine.GoRulesStateful = engine.StatefulRules(info.Stateful, info.Modules, analyzers)
	engine.GoRulesBuild = info.Build()
	engine.GoRulesHere = info.Here
	cli.BuiltBy = info.Version
	engine.GoRulesOpening = engine.OpeningRules(info.Opening, info.Modules, analyzers)
}

// validateRules refuses what go vet refuses, before anything reads the
// analyzers. Each module is checked alone: two that no configuration sees
// together can list the same published analyzer.
func validateRules(goRules []*analysis.Analyzer) error {
	next := 0
	for i, n := range engine.GoRuleCounts {
		if err := analysis.Validate(goRules[next : next+n]); err != nil {
			module := "a module"
			if i < len(engine.GoRuleModules) {
				module = engine.GoRuleModules[i]
			}
			return fmt.Errorf("the Go rules of %s: %w%s", module, err, renaming(err, goRules[next:next+n]))
		}
		next += n
	}
	return nil
}

// renaming says how to go on after an error of analysis.Validate about the name
// of a rule, and nothing after another error.
func renaming(err error, rules []*analysis.Analyzer) string {
	for _, a := range rules {
		if a == nil || err.Error() != fmt.Sprintf("invalid analyzer name %q", a) {
			continue
		}
		name := engine.AnalyzerName(a.Name)
		if name == "" {
			break
		}
		rename := escape.NewCommand("golyze", "rule", "rename", "local/"+a.Name, "local/"+name)
		return fmt.Sprintf(": a Name has to be a Go identifier. Change it, for example to %s, then run %s", name, rename.Raw())
	}
	return ""
}

// SourceDir is the root of the golyze module this binary was built from, or
// empty when the build trimmed paths. Builds with Go rules import golyze
// from it.
func SourceDir() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok || !filepath.IsAbs(file) {
		return ""
	}
	return filepath.Dir(filepath.Dir(file))
}

func init() { engine.SourceDir = SourceDir }

// tuneGC has a process that lints and ends collect garbage only past a limit (see
// package memory). It reports false when it leaves the collector alone.
func tuneGC() bool {
	if !memory.Start() {
		return false
	}
	// The whole limit: 2GiB left prometheus's and tailscale's larger heaps
	// 4 to 5% slower.
	engine.PrepareHeap = sync.OnceFunc(func() { hugePageHeap(int(memory.Now())) })
	return true
}
