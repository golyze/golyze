package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/engine"
)

// TestLongRun checks that only a run that takes long says so, and that it changes
// nothing on standard output.
func TestLongRun(t *testing.T) {
	changedRepo(t)
	after := engine.LongAfter
	t.Cleanup(func() { engine.LongAfter = after })
	// run leaves out the line that this is about.
	timed := func(args ...string) (int, string, string) {
		var stdout, stderr strings.Builder
		code := Main(args, &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}
	const took = "golyze: this run took "
	for _, args := range [][]string{{"run", "--no-cache"}, {"run", "--no-cache", "--format", "json"}, {"run", "--no-cache", "--new=HEAD"}} {
		engine.LongAfter = after
		code, stdout, stderr := timed(args...)
		if strings.Contains(stderr, took) {
			t.Errorf("%q: a short run printed %s", args, stderr)
		}
		engine.LongAfter = time.Millisecond
		longCode, longStdout, longStderr := timed(args...)
		if strings.Count(longStderr, took) != 1 {
			t.Errorf("%q: a long run printed %s", args, longStderr)
		}
		if longCode != code || longStdout != stdout {
			t.Errorf("%q: a long run exits %d with %s, a short one %d with %s", args, longCode, longStdout, code, stdout)
		}
	}
	if _, _, stderr := timed("run", "--no-cache", "--timing"); strings.Contains(stderr, took) {
		t.Errorf("--timing printed the line that points to it: %s", stderr)
	}
}
