// Package golyzemain is golyze's command as a library, so that a build of golyze
// can carry a repository's Go rules: golyze generates a main package that
// calls Main with the rule modules' analyzers, builds it once per
// combination of rule modules, and runs it in its own place.
package golyzemain

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"

	"golang.org/x/tools/go/analysis"

	"github.com/wadackel/golyze/internal/cli"
	"github.com/wadackel/golyze/internal/engine"
	"github.com/wadackel/golyze/internal/worker"
)

// Main runs golyze with args and returns the exit code. goRules are the
// analyzers of the repository's Go rules; golyze's own command passes none.
func Main(args []string, stdout, stderr io.Writer, goRules []*analysis.Analyzer) int {
	tuneGC()
	if goRules != nil {
		engine.GoRules = goRules
		engine.IsWorker = true
		exe, _ := os.Executable()
		engine.GoRulesHeld = worker.Scanned(exe)
	}
	return cli.Main(args, stdout, stderr)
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

// tuneGC turns off proportional GC for this short-lived process and
// collects only past a memory limit. A run allocates its whole working set
// up front and keeps most of it to the end, so the default GOGC=100 spends
// a third of the CPU on collections that free little.
func tuneGC() {
	if os.Getenv("GOGC") != "" || os.Getenv("GOMEMLIMIT") != "" {
		return
	}
	const limit = 3 << 30
	debug.SetGCPercent(-1)
	debug.SetMemoryLimit(limit)
	// The whole limit: 2GiB left prometheus's and tailscale's larger heaps
	// 4 to 5% slower.
	engine.PrepareHeap = sync.OnceFunc(func() { hugePageHeap(limit) })
}
