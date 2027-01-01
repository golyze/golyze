// Package cachetest compares what golyze reports with the cache that earlier
// runs left and with an empty one. Only tests and the command generate use it.
package cachetest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// Runner runs golyze with the cache in a directory. It returns what the user
// sees, in an order that is the same for every run, and a log.
type Runner func(cacheDir string) (reported []string, log string)

// Runs is what two runs on the same files reported.
type Runs struct {
	Cached, Fresh []string
	// Log is that of the cached run.
	Log string
}

// Compare runs golyze with cacheDir as earlier runs left it, and with emptyDir.
// That is an empty cache rather than none: with --no-cache, golyze still uses
// the binary it has built with the repository's Go rules.
func Compare(cacheDir, emptyDir string, run Runner) Runs {
	var r Runs
	r.Cached, r.Log = run(cacheDir)
	r.Fresh, _ = run(emptyDir)
	return r
}

// Diff lists what only one of the runs reported, and which of them gave no
// result. It is empty when they agree, also on the order.
func (r Runs) Diff() string {
	var b strings.Builder
	only := func(what string, a, other []string) {
		left := slices.Clone(other)
		for _, line := range a {
			if i := slices.Index(left, line); i >= 0 && !strings.HasPrefix(line, noResult) {
				left = slices.Delete(left, i, i+1)
				continue
			}
			fmt.Fprintf(&b, "%s: %s\n", what, line)
		}
	}
	only("with the cache", r.Cached, r.Fresh)
	only("with an empty one", r.Fresh, r.Cached)
	if b.Len() == 0 && !slices.Equal(r.Cached, r.Fresh) {
		fmt.Fprintf(&b, "in another order with the cache: %q\n", r.Cached)
	}
	return b.String()
}

// Ended reports whether both runs gave a result.
func (r Runs) Ended() bool {
	return !slices.ContainsFunc(slices.Concat(r.Cached, r.Fresh), func(line string) bool { return strings.HasPrefix(line, noResult) })
}

// Check fails t when a run with cacheDir differs from one with an empty cache.
// It returns what the second one reported, and the log of the first.
func Check(t testing.TB, step, cacheDir string, run Runner) (fresh []string, log string) {
	t.Helper()
	r := Compare(cacheDir, t.TempDir(), run)
	if diff := r.Diff(); diff != "" {
		t.Errorf("%s: the cache changes what golyze reports\n%slog of the cached run:\n%s", step, diff, r.Log)
	}
	return r.Fresh, r.Log
}

// Command runs golyze in a directory. It is a process for each run, because
// golyze keeps some of what it reads for as long as it runs, such as go.mod
// files, and two runs in one process could be wrong together.
type Command struct {
	Exe, Dir string
	Env      []string // beside that of this process
	Args     []string // what to lint
	// Limit is how long a run may take.
	Limit time.Duration
}

// noResult starts the only line of a run that did not end by itself. Diff lists
// it also when both runs have it.
const noResult = "golyze gives no result: "

var (
	// stackTrace is what follows the line about a panic of a rule. It has
	// addresses, which no two runs share. golyze indents it below its error,
	// and cuts a long one in the middle of a line.
	stackTrace = regexp.MustCompile(`(?m)^ +goroutine \d+ .*:\n(?: +.*\n)*`)
	crash      = regexp.MustCompile(`(?m)^(?:fatal error|panic): .*`)
)

// timed matches the lines that golyze prints on standard error only when something
// takes long, also about the state that a run compares with.
var timed = regexp.MustCompile(`(?m)^golyze: (?:at [^:\n]+: )?(?:building golyze with your Go rules; |still loading the packages after |\d+ of \d+ packages done after |finishing after |this run took \d|(?:the type check|\S+) has been running on ).*\n`)

// Untimed is what golyze printed without the lines that depend on how fast the
// machine is, for a test that compares all of it.
func Untimed(out string) string { return timed.ReplaceAllString(out, "") }

// Run is a Runner without a log.
func (c Command) Run(cacheDir string) ([]string, string) {
	ctx, cancel := context.WithTimeout(context.Background(), c.Limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Exe, append([]string{"run", "--format", "text"}, c.Args...)...)
	cmd.Dir = c.Dir
	// GOWORK of the caller would hide the go.work files of the edits.
	cmd.Env = append(append(os.Environ(), c.Env...), "GOWORK=", "GOLYZE_CACHE="+cacheDir)
	// A go command that golyze started can outlive it and hold its output.
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return []string{fmt.Sprintf("%sit did not end within %v", noResult, c.Limit)}, ""
	}
	if _, exited := errors.AsType[*exec.ExitError](err); err != nil && !exited {
		return []string{noResult + err.Error()}, ""
	}
	if line := crash.Find(stderr.Bytes()); line != nil {
		return []string{noResult + string(line)}, ""
	}
	return append(linesOf(stdout.String(), stderr.String()), fmt.Sprintf("exit code %d", cmd.ProcessState.ExitCode())), ""
}

func linesOf(stdout, stderr string) []string {
	var lines []string
	for _, out := range []string{stdout, stackTrace.ReplaceAllString(Untimed(stderr), "")} {
		if out != "" {
			lines = append(lines, strings.Split(strings.TrimSuffix(out, "\n"), "\n")...)
		}
	}
	slices.Sort(lines)
	return lines
}

// Files holds the content of files by their slash-separated paths. A path that
// ends with a slash is an empty directory.
type Files map[string]string

// Write writes the files below dir.
func (f Files) Write(dir string) error {
	for name, content := range f {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Edit is what a user changes between two runs.
type Edit struct {
	Name   string
	Write  Files
	Remove []string
}

// Apply makes the edit below dir. The function it returns takes it back.
func (e Edit) Apply(dir string) (undo func() error, err error) {
	before, added := Files{}, []string{}
	names := slices.Clone(e.Remove)
	for name := range e.Write {
		names = append(names, name)
	}
	for _, name := range names {
		content, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		switch {
		case err == nil:
			before[name] = string(content)
		case errors.Is(err, fs.ErrNotExist):
			added = append(added, firstMissing(dir, name))
		default:
			return nil, err
		}
	}
	for _, name := range e.Remove {
		if err := os.Remove(filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			return nil, err
		}
	}
	if err := e.Write.Write(dir); err != nil {
		return nil, err
	}
	return func() error {
		for _, path := range added {
			if err := os.RemoveAll(path); err != nil {
				return err
			}
		}
		return before.Write(dir)
	}, nil
}

// firstMissing is the topmost part of name that dir does not have, so that no
// directory stays when a file added in it goes.
func firstMissing(dir, name string) string {
	path := dir
	for part := range strings.SplitSeq(strings.TrimSuffix(name, "/"), "/") {
		path = filepath.Join(path, part)
		if _, err := os.Lstat(path); err != nil {
			break
		}
	}
	return path
}
