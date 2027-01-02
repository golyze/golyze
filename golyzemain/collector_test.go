package golyzemain

import (
	"io"
	"math"
	"runtime"
	"runtime/debug"
	"testing"

	"github.com/golyze/golyze/internal/memory/initgc"
)

// collected counts the collections before this package was initialized, which comes after
// all of golyze.
var collected = func() uint32 {
	var s runtime.MemStats
	runtime.ReadMemStats(&s)
	return s.NumGC
}()

func TestNoCollectionWhilePackagesInitialize(t *testing.T) {
	if collected > 0 {
		t.Errorf("%d collections, want none: GODEBUG=inittrace=1 shows which packages come before internal/memory/initgc", collected)
	}
}

// TestCollector covers that only a run that ends keeps the collector off after the
// initialization, and only when the user has no settings.
func TestCollector(t *testing.T) {
	initgc.End()
	user := debug.SetGCPercent(-1)
	for _, tc := range []struct {
		name, variable string
		args           []string
		want           int
	}{
		{"run", "", []string{"run", "--help"}, -1},
		{"server", "", []string{"lsp", "--help"}, user},
		{"GOGC", "GOGC", []string{"run", "--help"}, user},
		{"GOMEMLIMIT", "GOMEMLIMIT", []string{"run", "--help"}, user},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GOGC", "")
			t.Setenv("GOMEMLIMIT", "")
			if tc.variable != "" {
				t.Setenv(tc.variable, "100")
			}
			t.Cleanup(func() { initgc.End(); debug.SetMemoryLimit(math.MaxInt64) })
			debug.SetGCPercent(-1) // as the initialization leaves it
			if code := Main(tc.args, io.Discard, io.Discard, nil); code != 0 {
				t.Fatalf("exit %d", code)
			}
			if got := debug.SetGCPercent(-1); got != tc.want {
				t.Errorf("golyze %s leaves the collector at %d, want %d", tc.args[0], got, tc.want)
			}
		})
	}
}
