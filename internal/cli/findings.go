package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/memory"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/report"
)

// findings is what golyze internal-findings writes. While it runs it also
// prints values that hold only a Warning.
type findings struct {
	Warning string
	// Issues has the suppressed ones too, for changed.Match.
	Issues  []report.Issue
	Errors  []string
	Untyped []string
	// ImportsUntyped and Failed are those of the engine's Result.
	ImportsUntyped, Failed []string
	// ModuleDirs is that of the engine's Result.
	ModuleDirs []string
	// Toolchain is that of the engine's Result.
	Toolchain string
	// OldGo is the result with the `go` lines, build constraints and file names from
	// before the change, when it raised a line or brought a file into the build. This
	// one is then with the lines of now, and for such a file with it in the build.
	OldGo *findings
	// Unmatched are the patterns that matched nothing, and Err is why the
	// run failed; with either there is no result.
	Unmatched []string
	Err       string
	// Config: Err is a mistake in a configuration.
	Config bool
	// Part is the result of a part, in place of the lists above.
	Part *engine.Part
	// Slow says that the process had too little memory.
	Slow *memory.Slow
}

// checked returns a function that reports whether the run linted a file, by its path in
// the working tree: not in a module that it did not have, nor in a package that did not
// type-check.
func (f *findings) checked(tree *changed.Tree) func(file string) bool {
	untyped := map[string]bool{}
	for _, name := range f.Untyped {
		untyped[name] = true
	}
	return func(file string) bool {
		at := tree.PathForGo(file)
		return !untyped[at] && slices.ContainsFunc(f.ModuleDirs, func(module string) bool {
			dir, ok := pathname.Below(module, filepath.Dir(at))
			return ok && baseline.InModule(module, filepath.ToSlash(dir))
		})
	}
}

// findingsInput is what golyze internal-findings reads. The golyze that lints a copy of
// the repository hands Tree on to those that it starts itself.
type findingsInput struct {
	Names    bool // lint nothing and name the Go rules of this golyze
	Tree     *treeInput
	Config   string // the file that applies to every file, if one does
	CacheDir string // empty runs without a cache
	Procs    int
	Verbose  bool // print phase timings to stderr
	// Part is set for the part of a run that needs the Go rules of this golyze.
	Part *partInput
	// The run is a part of one with edited files, as a pass of --fix is.
	passFiles
}

// partInput are the options that a part has from its run.
type partInput struct {
	Fresh           bool // tell what this golyze could report on
	Timing          bool // tell what the rules cost
	LeaveOutUnbuilt bool
	Listed          bool
	Held            bool
	Sole            []string // the only rules that have to run, or nil
}

// treeInput says of a run that it is one in a copy of the repository.
type treeInput struct {
	// Root is the copy of the file system's root, and Places where its files are in the
	// original.
	Root   string
	Places changed.Places
	// Start is where the run on the working tree was started.
	Start string
	// Own is the root of a repository whose files in the copy have the configurations
	// that are there too, or empty.
	Own string
	// RaiseGo, Files and OldGo are those of engine.Options.
	RaiseGo map[string]string
	Files   string
	OldGo   bool
}

// inputOfPart returns what the golyze for a part of the run with these options reads.
// What a part need not know is in notForPart of the test.
func inputOfPart(o engine.Options, tree *treeInput) findingsInput {
	in := findingsInput{
		Tree: tree, CacheDir: o.CacheDir, Procs: o.Procs, Verbose: o.Log != nil,
		Part:      &partInput{Fresh: o.Fresh || o.Fewer, Timing: o.Timing, LeaveOutUnbuilt: o.LeaveOutUnbuilt, Listed: o.Listed, Held: o.Held},
		passFiles: passFiles{Edited: o.Edited, Temp: o.TempDir},
	}
	if o.Sole {
		in.Part.Sole = o.Rules
	}
	return in
}

// options returns those of the run that the input asks for, but for the patterns, the
// configurations and where the run writes.
func (in findingsInput) options() engine.Options {
	o := engine.Options{CacheDir: in.CacheDir, Procs: in.Procs, Edited: in.Edited, TempDir: in.Temp, SkipUnread: true}
	if t := in.Tree; t != nil {
		o.RaiseGo, o.Files, o.OldGo, o.CopyBelow = t.RaiseGo, t.Files, t.OldGo, t.Root
	}
	if p := in.Part; p != nil {
		o.Part, o.Fresh, o.Timing, o.LeaveOutUnbuilt, o.Listed = true, p.Fresh, p.Timing, p.LeaveOutUnbuilt, p.Listed
		o.Rules, o.Sole, o.Held = p.Sole, p.Sole != nil, p.Held
	} else {
		o.Compare, o.Progress, o.KeepAtImports = true, true, in.Tree != nil
	}
	return o
}

// findingsCommand lints for another golyze: in the copy of a repository for
// runChanged, or the files that need its Go rules for golyzes.
var findingsCommand = command{
	name:    "internal-findings",
	usage:   "golyze internal-findings [flags] [packages]",
	hidden:  true,
	maxArgs: anyArgs,
	setup: func(fs *flag.FlagSet) runFunc {
		inFD := fs.Int("in", 0, "file descriptor to read what to do from, and whose end ends this process")
		outFD := fs.Int("out", 1, "file descriptor to write the findings to")
		return func(inv invocation) int {
			stopped := stopSignal()
			go func() { <-stopped; endSelf() }()
			in, results := pipes(*inFD, *outFD)
			var input findingsInput
			err := json.NewDecoder(in).Decode(&input)
			if err == nil && len(input.Edited) > 0 {
				err = input.check()
			}
			if err != nil {
				printError(inv.stderr, err)
				return 2
			}
			go func() {
				// Whoever waits for the findings is gone.
				_, _ = io.Copy(io.Discard, in)
				input.remove()
				endSelf()
			}()
			out := json.NewEncoder(results)
			found := findings{Part: &engine.Part{Rules: engine.GoRuleNames()}}
			if !input.Names {
				if found, err = findingsFor(input, inv, out); err != nil {
					printError(inv.stderr, err)
					return 2
				}
				found.Slow = memory.Report()
			}
			if err := out.Encode(found); err != nil {
				printError(inv.stderr, err)
				return 2
			}
			return 0
		}
	},
}

// findingsFor lints as the input asks for. Why the run failed is in the findings.
func findingsFor(input findingsInput, inv invocation, out *json.Encoder) (findings, error) {
	o := input.options()
	o.Patterns, o.Warn = inv.args, &warningEncoder{out: out}
	if input.Verbose {
		o.Log = inv.stderr
	}
	// A part has it too, and keeps it from what it starts.
	var lock []*os.File
	if input.Tree != nil {
		lock = changed.KeepLock()
	}
	if input.Part == nil {
		others := &golyzes{tree: input.Tree, lock: lock}
		if input.Verbose {
			others.stderr = inv.stderr
		}
		o.Golyzes = others
	}
	stop := func() []byte { return nil }
	if o.Timing {
		var err error
		if stop, err = startCPUProfile(""); err != nil {
			return findings{}, err
		}
	}
	var found findings
	res, err := findingsOf(o, input.Config, input.Tree)
	profile := stop()
	if err == nil && res.Times != nil && res.Part != nil {
		res.Part.Times, err = res.Times.Table(profile)
	}
	if err != nil {
		found.Err = err.Error()
		var ce *engine.ConfigError
		if ue, ok := errors.AsType[*engine.UsageError](err); ok {
			found = findings{Unmatched: ue.Patterns}
		}
		found.Config = errors.As(err, &ce)
	} else if found.Part = res.Part; found.Part == nil {
		found.Issues = slices.Concat(res.Issues, res.Suppressed)
		found.Untyped, found.ModuleDirs, found.Toolchain = res.Untyped, res.ModuleDirs, res.Toolchain
		found.ImportsUntyped, found.Failed = res.ImportsUntyped, res.Failed
		for _, e := range res.Errors {
			found.Errors = append(found.Errors, e.Error())
		}
	}
	return found, nil
}

// warningEncoder prints what a run warns of as findings.
type warningEncoder struct {
	mu  sync.Mutex // the parts of a run warn at any time
	out *json.Encoder
}

func (w *warningEncoder) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(p), w.out.Encode(findings{Warning: string(p)})
}

func findingsOf(o engine.Options, configFile string, tree *treeInput) (*engine.Result, error) {
	var err error
	if o.Dir, err = os.Getwd(); err != nil {
		return nil, err
	}
	if tree != nil && tree.Own != "" {
		if o.Configs, err = ownConfigs(tree.Root, tree.Own, configFile); err != nil {
			return nil, &engine.ConfigError{Err: err}
		}
		return lintOld(o, tree.Root)
	}
	o.Configs = config.Nearest(engine.Presets)
	if configFile != "" {
		c, err := config.Load(configFile, engine.Presets)
		if err != nil {
			return nil, err
		}
		o.Configs = config.Every(c)
	}
	if tree == nil {
		return engine.Run(o)
	}
	key, err := json.Marshal(tree.Places)
	if err != nil {
		return nil, err
	}
	o.Configs = o.Configs.For(placedIn(tree.Root, tree.Start, &tree.Places), string(key)).WithOldIDs(tree.Places.OldIDs)
	return lintOld(o, tree.Root)
}

func lintOld(o engine.Options, tree string) (*engine.Result, error) {
	res, err := engine.Run(o)
	if err == nil && checkOld != nil {
		err = checkOld(res, tree, o.Dir)
	}
	return res, err
}

// checkOld looks at each run on the old code in the tests. Users have no such check:
// a comparison that is a little off helps them more than none.
var checkOld func(res *engine.Result, tree, dir string) error
