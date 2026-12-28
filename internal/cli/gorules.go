package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/memory"
	"github.com/golyze/golyze/internal/worker"
)

// runWithGoRules turns this process into the golyze built with the
// repository's Go rules, running the command there, when the configuration
// enables any. It then does not return: the output goes to the process's own
// stdout and stderr, and the caller's deferred calls do not run. It returns
// true with the exit code when that fails.
func runWithGoRules(cfg *config.Config, command string, args []string, stderr io.Writer) (int, bool) {
	dirs := engine.GoRuleDirs(cfg)
	if len(dirs) == 0 {
		return 0, false
	}
	return execWithGoRules(dirs, command, args, stderr), true
}

// lintWithGoRules is runWithGoRules for a command that lints, with the
// configuration of dir. A mistake in that one fails the command only if it
// applies to a linted file, which the engine finds.
func lintWithGoRules(lookup *config.Lookup, dir, command string, args []string, stderr io.Writer) (int, bool) {
	cfg, err := lookup.In(dir)
	if err != nil {
		return 0, false
	}
	dirs := engine.GoRuleDirs(cfg)
	if len(dirs) == 0 {
		return 0, false
	}
	bin, err := findGolyze(dirs, stderr)
	switch {
	case err == nil:
		return become(bin, command, args, stderr), true
	case lookup.Every() != nil:
		printError(stderr, err)
		return 2, true
	}
	return 0, false
}

// execWithGoRules is runWithGoRules once the rule directories are known. It
// returns only when it fails.
func execWithGoRules(dirs []string, command string, args []string, stderr io.Writer) int {
	bin, err := findGolyze(dirs, stderr)
	if err != nil {
		printError(stderr, err)
		return 2
	}
	return become(bin, command, args, stderr)
}

// become replaces this process with bin. It returns only when it fails.
func become(bin, command string, args []string, stderr io.Writer) int {
	// Not a child process: SIGKILL cannot be passed on, and a rule that never
	// returns would outlive golyze.
	err := worker.Exec(bin, append(strings.Fields(command), args...))
	printError(stderr, err)
	return 2
}

// holdGolyze is what the tests replace, since a build takes long.
var holdGolyze = worker.Hold

// findGolyze returns the golyze with the Go rules in dirs, and builds it when
// there is none.
func findGolyze(dirs []string, stderr io.Writer) (string, error) {
	ruleBuild, err := worker.RuleBuild()
	if err != nil {
		return "", err
	}
	o := worker.Options{CacheDir: cache.DefaultDir(), RuleDirs: dirs, RuleBuild: ruleBuild, Log: stderr}
	o.InFull = func(why error) {
		printError(stderr, fmt.Errorf("compiled all of golyze and not only your Go rules: %w", why))
	}
	if o.CacheDir == "" {
		o.CacheDir = filepath.Join(os.TempDir(), "golyze")
	}
	if engine.IsWorker {
		exe, _ := os.Executable()
		// As the golyze that built this one does it, for the same binaries.
		info := worker.InfoOf(exe)
		o.SourceDir, o.BuildID, o.Version, o.Published, o.Release = info.SourceDir, info.BuildID, info.Version, info.Published, info.Release
	} else {
		o.SourceDir, o.BuildID, o.Version, o.Published, o.Release = engine.SourceDir(), engine.BinaryID(), version(), worker.PublishedSource(), worker.ThisRelease()
	}
	return holdGolyze(o)
}

// goRuleNames returns the names of the Go rules in dirs, which only a golyze
// built with them knows. That they do not build is a ConfigError.
func goRuleNames(dirs []string, stderr io.Writer) ([]string, error) {
	bin, err := findGolyze(dirs, stderr)
	if err != nil {
		return nil, &engine.ConfigError{Err: err}
	}
	found, err := readFindings(exec.Command(bin, findingsCommand.name, "-names"), findingsInput{}, stderr, func(string) {})
	if err != nil {
		return nil, fmt.Errorf("golyze with the Go rules of %s: %w", strings.Join(dirs, ", "), err)
	}
	return found.Part.Rules, nil
}

// golyzes is the engine.Golyzes of a run.
type golyzes struct {
	stderr io.Writer
	// The run is one of golyze internal-findings in a copy of the repository:
	// these are its own flags, what it read, and the lock on the copy.
	args   []string
	places *changed.Places
	lock   []*os.File
	// group is set for a run that must leave none of the processes that it
	// started.
	group *golyzeGroup
}

func (g *golyzes) Find(dirs []string) (string, error) { return findGolyze(dirs, g.stderr) }

// Run cannot replace the process, which has files of its own to lint. The
// other golyze ends with it all the same (see findingsCommand).
func (g *golyzes) Run(ctx context.Context, bin string, o engine.Options) (*engine.Part, error) {
	args := []string{findingsCommand.name, "-part", "-cache", o.CacheDir, "-j", strconv.Itoa(o.Procs)}
	if o.Log != nil {
		args = append(args, "-v")
	}
	if o.Timing {
		args = append(args, "-timing")
	}
	if o.Fresh || o.Fewer {
		args = append(args, "-fresh")
	}
	if o.Sole {
		args = append(args, "-sole", strings.Join(o.Rules, ","))
	}
	if o.Held {
		args = append(args, "-held")
	}
	if g.group != nil {
		var done func()
		ctx, done = g.group.enter(ctx)
		defer done()
	}
	cmd := exec.CommandContext(ctx, bin, slices.Concat(args, g.args, []string{"--"}, o.Patterns)...)
	// The patterns are relative to it, and the default ./... is what is below it.
	cmd.Dir = o.Dir
	cmd.ExtraFiles = g.lock
	cmd.Env = append(cmd.Environ(), memory.Others()...)
	if g.group != nil {
		ownGroup(cmd)
		defer endGroup(cmd)
	}
	input := findingsInput{passFiles: passFiles{Edited: o.Edited, Temp: o.TempDir}, LeaveOutUnbuilt: o.LeaveOutUnbuilt, Listed: o.Listed}
	if g.places != nil {
		input.Places = *g.places
	}
	found, err := readFindings(cmd, input, g.stderr, func(warning string) {
		if o.Warn != nil {
			_, _ = io.WriteString(o.Warn, warning)
		}
	})
	switch {
	case err != nil:
		return nil, fmt.Errorf("golyze with the Go rules of %s: %w", strings.Join(worker.InfoOf(bin).RuleDirs, ", "), err)
	case found.Err != "" && found.Config:
		return nil, &engine.ConfigError{Err: errors.New(found.Err)}
	case found.Err != "":
		return nil, errors.New(found.Err)
	case found.Part == nil:
		// The code changed since the run that this is a part of listed it.
		return nil, fmt.Errorf("%q match no packages", found.Unmatched)
	}
	return found.Part, nil
}
