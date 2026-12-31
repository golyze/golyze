package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/fix"
	"github.com/golyze/golyze/internal/memory"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/worker"
)

// fixFlags say which fixes a run applies.
type fixFlags struct {
	safe, suggestions, diff bool
	// recorded also fixes what the baseline has.
	recorded bool
}

func (f *fixFlags) declare(fs *flag.FlagSet) {
	fs.BoolVar(&f.safe, "fix", false, "apply the safe fixes, and report the findings that are left")
	fs.BoolVar(&f.suggestions, "fix-suggestions", false, "apply the safe fixes and the suggestions, which need a look afterwards")
	fs.BoolVar(&f.diff, "diff", false, "with --fix or --fix-suggestions, print a diff instead of the findings; no file is written")
	fs.BoolVar(&f.recorded, "recorded", false, "with --fix or --fix-suggestions, also fix the findings that the baseline has")
}

func (f *fixFlags) on() bool { return f.safe || f.suggestions }

// check returns an error for flags that do not go together. config is the value
// of --config, which each pass reads again in a process of its own.
func (f *fixFlags) check(config string, since bool) error {
	if f.recorded && !f.on() {
		return errors.New("--recorded needs --fix or --fix-suggestions; golyze baseline --findings lists what is recorded")
	}
	if f.recorded && since {
		return errors.New("--recorded fixes what was there before, and --new only what was added since: use one of them")
	}
	if f.diff && !f.on() {
		return errors.New("--diff needs --fix or --fix-suggestions")
	}
	if !f.on() || config == "" || config == os.DevNull {
		return nil
	}
	path, err := filepath.Abs(config)
	if err != nil {
		return err
	}
	fi, err := os.Stat(config) // not path, whose .. can lead elsewhere
	if err != nil {
		return nil // reading it says why
	}
	// Another process has other files under these names.
	own := path == "/dev/stdin" || strings.HasPrefix(path, "/dev/fd/") || strings.HasPrefix(path, "/proc/")
	if own || !fi.Mode().IsRegular() {
		return fmt.Errorf("--fix and --fix-suggestions read the configuration several times, so --config has to name a regular file: %s", config)
	}
	return nil
}

// more says, after the findings of a run, how many of them the next flag
// fixes, or "" for none. safe is the number that --fix does.
func (f *fixFlags) more(issues []report.Issue, safe int) string {
	n, more, flag := safe, "", "--fix"
	switch {
	case f.suggestions:
		return ""
	case f.safe:
		n, more, flag = 0, "more ", "--fix-suggestions"
		for _, is := range issues {
			if fx := is.Fix(); fx != nil && !fx.Safe && is.Level != "shadow" {
				n++
			}
		}
	}
	switch n {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf("1 %sfinding can be fixed with %s\n", more, flag)
	}
	return fmt.Sprintf("%d %sfindings can be fixed with %s\n", n, more, flag)
}

// fixing is a run that applies fixes.
type fixing struct {
	flags   fixFlags
	config  string // the value of --config
	options engine.Options
	hidden  bool // the baseline hides findings
	start   time.Time
	warn    io.Writer
}

// apply finds what the fixes of a run's findings change, and writes it unless
// a diff was asked for. hold keeps signals from ending the process.
func (f *fixing) apply(issues []report.Issue, cmp *comparison, stderr io.Writer) (files []fix.File, fixed []report.Issue, err error) {
	stop, err := newInterruptible()
	if err != nil {
		return nil, nil, err
	}
	defer stop.end()
	o := f.options
	fx := &fixer{
		suggestions: f.flags.suggestions, baseline: f.hidden, dir: f.options.Dir, stderr: stderr, start: f.start,
		disk: map[string][]byte{}, now: map[string][]byte{}, dropped: map[ruleIn]bool{},
	}
	if cmp != nil {
		o, fx.added = cmp.options, cmp.stillAdded
	}
	fx.lint = func(edited map[string][]byte) (*passResult, error) {
		return lintPass(passRequest{
			passFiles: passFiles{Edited: edited, Temp: stop.temp}, Patterns: o.Patterns, Config: f.config, CacheDir: o.CacheDir, Procs: o.Procs, Verbose: o.Log != nil,
			Compare: o.Compare, Baseline: o.Baseline && !f.flags.recorded, Rules: o.Rules,
		}, stderr, f.warn)
	}
	if err := fx.run(issues); err != nil {
		return nil, nil, err
	}
	files, fixed = fx.result()
	fx.writeNotes(fixed, fx.lostImports())
	if f.flags.diff {
		return files, fixed, nil
	}
	stop.hold.Lock()
	defer stop.hold.Unlock()
	err = fix.WriteAll(fix.Batch{Files: files, InnerLinks: true})
	if _, left := errors.AsType[*fix.LeftError](err); err != nil && !left {
		err = fmt.Errorf("no file was changed: %w", err)
	}
	return files, fixed, err
}

// writeDiff prints what changed in the files, with their paths relative to
// dir, where `git apply -p1` looks for them. named: the run had targets.
func writeDiff(stdout, stderr io.Writer, files []fix.File, dir string, named bool) error {
	outside := false
	err := fix.WriteDiff(stdout, files, func(file string) string {
		if rel, err := filepath.Rel(dir, file); err == nil {
			file = rel
		}
		outside = outside || !filepath.IsLocal(file)
		return filepath.ToSlash(file)
	})
	if outside {
		or := ""
		if !named {
			or = ", or pass ./... for the files below this one alone"
		}
		fmt.Fprintf(stderr, "golyze: the diff changes files outside this directory, which git apply refuses; run golyze from a directory that holds them all%s\n", or)
	}
	return err
}

// afterFixes is what golyze internal-fixed reads.
type afterFixes struct {
	Fixed []report.Issue
	Slow  *memory.Slow
}

// reportFixed reports what was fixed and what is left, with the same flags as
// this run, in a golyze that sees the new files.
func reportFixed(inv invocation, fixed []report.Issue) (int, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	cmd := exec.Command(exe, append([]string{fixedName, "-in", "3"}, inv.line...)...)
	slow := memory.Report()
	share, ended := memory.Lend()
	defer ended()
	cmd.Env = append(cmd.Environ(), share...)
	cmd.Stdin = os.Stdin
	cmd.Stderr = inv.stderr
	// The process ends when this one does. Its standard input would not do for
	// that: a Go rule can wait for the end of it.
	in, alive, err := os.Pipe()
	if err != nil {
		return 0, err
	}
	defer func() { _ = in.Close() }()
	defer func() { _ = alive.Close() }()
	cmd.ExtraFiles = []*os.File{in}
	worker.GiveStdout(cmd, inv.stdout)
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	_ = in.Close()
	_ = json.NewEncoder(alive).Encode(afterFixes{fixed, slow})
	err = cmd.Wait()
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		if ee.Exited() {
			return ee.ExitCode(), nil
		}
		// As when this process writes to a reader that is gone.
		if s, ok := ee.Sys().(syscall.WaitStatus); ok && s.Signaled() && s.Signal() == syscall.SIGPIPE {
			return 128 + int(syscall.SIGPIPE), nil
		}
	}
	return 0, err
}

const fixedName = "internal-fixed"

// fixedCommand is runCommand after the fixes were written.
var fixedCommand = command{
	takesPaths: runCommand.takesPaths,
	scoped:     runCommand.scoped,
	name:       fixedName,
	usage:      "golyze internal-fixed [flags] [packages or files]",
	hidden:     true,
	maxArgs:    anyArgs,
	setup: func(fs *flag.FlagSet) runFunc {
		inFD := fs.Int("in", 0, "file descriptor to read what was fixed from, and whose end ends this process")
		return setupRunAfter(fs, func() (*afterFixes, error) {
			after := &afterFixes{}
			return after, readInput(inputPipe(*inFD), after, func() {})
		})
	},
}
