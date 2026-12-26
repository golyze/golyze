package cli

import (
	"maps"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// signalWhenHeldEnv has the golyze that a test runs send itself this signal
// when it starts to write.
const signalWhenHeldEnv = "TEST_SIGNAL_WHEN_HELD"

const signalSent = "the test sends the signal\n"

func signalWhenHeld() {
	n, err := strconv.Atoi(os.Getenv(signalWhenHeldEnv))
	if err != nil {
		return
	}
	signalsHeld = func() {
		_, _ = os.Stderr.WriteString(signalSent)
		_ = syscall.Kill(os.Getpid(), syscall.Signal(n))
		// The signal is delivered at any time from now on.
		time.Sleep(100 * time.Millisecond)
	}
}

// A golyze that is stopped while it writes leaves all of its files. The signal
// comes before the first one, so it would end a golyze that did not hold it
// back with none.
func TestStoppedWhileWriting(t *testing.T) {
	violations := map[string]string{
		"go.mod": goMod,
		"m.go":   "package m\n\nimport (\n\t\"errors\"\n\t\"regexp\"\n)\n\nfunc F() {\n\terrors.New(\"a\")\n\terrors.New(\"b\")\n\tregexp.MustCompile(\"(\")\n}\n",
	}
	for _, c := range []struct {
		args  []string
		setup func(t *testing.T)
	}{
		{[]string{"init"}, func(t *testing.T) { initRepo(t, violations) }},
		{[]string{"rule", "new", "mine"}, func(t *testing.T) { initRepo(t, violations) }},
		// It rewrites the file of one rule and removes that of another.
		{[]string{"baseline", "update"}, func(t *testing.T) {
			initRepo(t, violations)
			wantInit(t, 0)
			put(t, map[string]string{"m.go": "package m\n\nimport \"errors\"\n\nfunc F() {\n\terrors.New(\"a\")\n}\n"})
		}},
	} {
		c.setup(t)
		before := files(t, ".")
		if code, stdout, stderr := run(c.args...); code != 0 {
			t.Fatalf("golyze %q: exit %d\n%s%s", c.args, code, stdout, stderr)
		}
		want := files(t, ".")
		if maps.Equal(before, want) {
			t.Fatalf("golyze %q wrote nothing", c.args)
		}
		for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
			// golyze leaves it ignored as well, so nothing would be tested.
			if ignoredAtStart[sig] {
				t.Logf("%v: ignored, not sent", sig)
				continue
			}
			c.setup(t)
			cmd := exec.Command(os.Args[0], c.args...)
			cmd.Env = append(os.Environ(), asGolyze+"=1", signalWhenHeldEnv+"="+strconv.Itoa(int(sig)))
			out, err := cmd.CombinedOutput()
			// A command that no longer holds signals back would get none.
			if got := files(t, "."); err != nil || !maps.Equal(got, want) || !strings.Contains(string(out), signalSent) {
				t.Errorf("golyze %q, %v: %v\n%s\nfiles %q\nwant %q", c.args, sig, err, out, got, want)
			}
		}
	}
}
