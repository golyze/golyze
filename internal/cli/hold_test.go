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
		"m.go": `package m

import (
	"errors"
	"regexp"
)

func F() {
	errors.New("a")
	errors.New("b")
	regexp.MustCompile("(")
}
`,
	}
	for i, c := range []struct {
		args  []string
		setup func(t *testing.T)
	}{
		{[]string{"init"}, func(t *testing.T) { initRepo(t, violations) }},
		{[]string{"rule", "new", "mine"}, func(t *testing.T) { initRepo(t, violations) }},
		{[]string{"rule", "add", "golang.org/x/tools/go/analysis/passes/nilness@" + toolsVersion()}, func(t *testing.T) {
			module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules: {}\n"})
		}},
		{[]string{"rule", "demote"}, func(t *testing.T) { demotable(t, atErrorIn, 31, 9, nil) }},
		{[]string{"rule", "rename", "local/noexit", "local/noquit"}, func(t *testing.T) {
			repository(t, map[string]string{"go.mod": goMod, ".golyze.yaml": guarded + "rules:\n  local/noexit: error\n", rulesFile: noExit, "a.go": exits})
			recordSome(t, "--rules", "local/noexit")
			put(t, map[string]string{rulesFile: strings.Replace(noExit, `"noexit"`, `"noquit"`, 1)})
		}},
		// It rewrites the file of one rule and removes that of another.
		{[]string{"baseline", "update"}, func(t *testing.T) {
			initRepo(t, violations)
			put(t, map[string]string{".golyze.yaml": initConfig})
			recordSome(t)
			put(t, map[string]string{"m.go": "package m\n\nimport \"errors\"\n\nfunc F() {\n\terrors.New(\"a\")\n}\n"})
		}},
	} {
		c.setup(t)
		before := committed(t)
		if code, stdout, stderr := run(c.args...); code != 0 {
			t.Fatalf("golyze %q: exit %d\n%s%s", c.args, code, stdout, stderr)
		}
		want := committed(t)
		if maps.Equal(before, want) {
			t.Fatalf("golyze %q wrote nothing", c.args)
		}
		signals := []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP}
		if i > 0 {
			signals = signals[:1] // holdSignals holds the same ones for every command
		}
		for _, sig := range signals {
			// golyze leaves it ignored as well, so nothing would be tested.
			if ignoredAtStart[sig] {
				t.Logf("%v: ignored, not sent", sig)
				continue
			}
			c.setup(t)
			// None of the commands writes a judgment here.
			kept := judgmentFiles(t)
			cmd := exec.Command(os.Args[0], c.args...)
			cmd.Env = append(os.Environ(), asGolyze+"=1", signalWhenHeldEnv+"="+strconv.Itoa(int(sig)))
			out, err := cmd.CombinedOutput()
			// A command that no longer holds signals back would get none.
			if got := committed(t); err != nil || !maps.Equal(got, want) || !maps.Equal(judgmentFiles(t), kept) || !strings.Contains(string(out), signalSent) {
				t.Errorf("golyze %q, %v: %v\n%s\nfiles %q\nwant %q", c.args, sig, err, out, got, want)
			}
		}
	}
}

// committed returns the files of the module, without those of git and the
// judgments, whose names differ with every setup.
func committed(t *testing.T) map[string]string {
	t.Helper()
	out := besidesGit(t)
	maps.DeleteFunc(out, func(name, _ string) bool { return strings.HasPrefix(name, ".golyze/feedback/") })
	return out
}

func judgmentFiles(t *testing.T) map[string]string {
	t.Helper()
	out := besidesGit(t)
	maps.DeleteFunc(out, func(name, _ string) bool { return !strings.HasPrefix(name, ".golyze/feedback/") })
	return out
}

// besidesGit is files without .git, which it does not even read: git can still
// be maintaining the repository after a commit, and removes its lock then.
func besidesGit(t *testing.T) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		if e.Name() != ".git" {
			maps.Copy(out, files(t, e.Name()))
		}
	}
	return out
}
