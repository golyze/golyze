package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/lsp"
	"github.com/golyze/golyze/internal/memory"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/tempdir"
)

// passRequest is what golyze internal-pass reads.
type passRequest struct {
	passFiles
	Patterns []string
	Config   string // the value of --config
	CacheDir string
	Procs    int
	Verbose  bool
	Compare  bool
	Baseline bool
	Rules    []string
}

// passFiles are the files with fixes, and a directory for what a pass writes.
type passFiles struct {
	Edited map[string][]byte
	Temp   string
}

// check refuses what golyze does not ask for: a pass removes Temp, and writes
// below it.
func (p passFiles) check() error {
	if !filepath.IsAbs(p.Temp) || !strings.HasPrefix(filepath.Base(p.Temp), tempPrefix) {
		return fmt.Errorf("%q is no directory for a pass", p.Temp)
	}
	for _, name := range slices.Sorted(maps.Keys(p.Edited)) {
		if !filepath.IsAbs(name) || filepath.Clean(name) != name {
			return fmt.Errorf("%q is no path of a file with fixes", name)
		}
	}
	return nil
}

// remove is for a pass that nobody waits for any more.
func (p passFiles) remove() {
	if p.check() == nil {
		_ = os.RemoveAll(p.Temp)
	}
}

// tempPrefix starts the name of the directory for the files of the passes.
// `./...` skips a name with a dot, should the directory be in the module.
const tempPrefix = lsp.TempPrefix

// passResult is what golyze internal-pass prints. While it runs it also
// prints values that hold only a Warning.
type passResult struct {
	Warning string
	Issues  []report.Issue
	// Fixes are those of Issues, whose encoding leaves them out, by index, also
	// the ones that golyze does not apply.
	Fixes      map[int]*report.Fix
	Hidden     []report.Issue
	Packages   []engine.Package
	TypeErrors []engine.TypeError
	Err        string
	Slow       *memory.Slow
}

func (r *passResult) issues() []report.Issue {
	for i, f := range r.Fixes {
		r.Issues[i].SetFix(f)
	}
	return r.Issues
}

func (r *passResult) warning() string { return r.Warning }

func (r *passResult) slow() *memory.Slow { return r.Slow }

// readInput reads what another golyze sends this process. When that one no
// longer waits, it calls gone and ends the process.
func readInput(from *os.File, input any, gone func()) error {
	if err := json.NewDecoder(from).Decode(input); err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(io.Discard, from)
		gone()
		endSelf()
	}()
	return nil
}

// lintPass runs golyze internal-pass: linters and Go rules keep what they found
// for the whole process, so a process lints once.
func lintPass(req passRequest, stderr, warn io.Writer) (*passResult, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, passName)
	share, ended := memory.Lend()
	defer ended()
	cmd.Env = append(cmd.Environ(), share...)
	res, err := readResult[passResult](cmd, req, stderr, func(warning string) { _, _ = io.WriteString(warn, warning) })
	if err == nil && res.Err != "" {
		err = errors.New(res.Err)
	}
	if err != nil {
		return nil, fmt.Errorf("cannot lint the code with the fixes: %w", err)
	}
	return res, nil
}

const passName = "internal-pass"

// passCommand lints the code with some fixes, for fixer.
var passCommand = command{
	name:   passName,
	usage:  "golyze internal-pass",
	hidden: true,
	setup: func(fs *flag.FlagSet) runFunc {
		inFD := fs.Int("in", 0, "file descriptor to read the pass from, and whose end ends this process")
		outFD := fs.Int("out", 1, "file descriptor to write the result to")
		return func(inv invocation) int {
			in, results := pipes(*inFD, *outFD)
			var req passRequest
			err := readInput(in, &req, func() { req.remove() })
			if err == nil {
				err = req.check()
			}
			if err != nil {
				printError(inv.stderr, err)
				return 2
			}
			out := json.NewEncoder(results)
			res, err := pass(req, inv.stderr, &passWarnings{out: out})
			if err != nil {
				res = &passResult{Err: err.Error()}
			}
			res.Slow = memory.Report()
			if err := out.Encode(res); err != nil {
				printError(inv.stderr, err)
				return 2
			}
			return 0
		}
	},
}

type passWarnings struct {
	mu  sync.Mutex // the parts of a run warn at any time
	out *json.Encoder
}

func (w *passWarnings) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(p), w.out.Encode(passResult{Warning: string(p)})
}

func pass(req passRequest, stderr, warn io.Writer) (*passResult, error) {
	dir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	lookup, err := configs(req.Config)
	if err != nil {
		return nil, err
	}
	o := engine.Options{
		Dir: dir, Patterns: req.Patterns, Config: lookup.Every(), Configs: lookup, Procs: req.Procs, CacheDir: req.CacheDir, Warn: warn,
		Compare: req.Compare, Baseline: req.Baseline, Rules: req.Rules, Fixes: true, Listed: true, Edited: req.Edited, SkipUnread: true, TempDir: req.Temp,
		Golyzes: &golyzes{stderr: stderr},
	}
	if req.Verbose {
		o.Log = stderr
	}
	run, err := engine.Run(o)
	if err != nil {
		return nil, err
	}
	return newPassResult(run), nil
}

func newPassResult(run *engine.Result) *passResult {
	res := &passResult{Issues: run.Issues, Fixes: map[int]*report.Fix{}, Hidden: run.Hidden, Packages: run.Listed, TypeErrors: run.TypeErrors}
	for i, is := range run.Issues {
		if f := is.OfferedFix(); f != nil {
			res.Fixes[i] = f
		}
	}
	return res
}

// interruptible has a directory for temporary files, which it removes at its end or
// when golyze is stopped by a signal. The signal waits for hold.
type interruptible struct {
	temp    string
	hold    sync.Mutex
	signals chan os.Signal
	pipes   chan os.Signal
}

func newInterruptible() (*interruptible, error) {
	i := &interruptible{signals: make(chan os.Signal, 1), pipes: make(chan os.Signal, 1)}
	// Nobody receives it: when the reader of stderr is gone, the fixes are
	// applied all the same.
	signal.Notify(i.pipes, syscall.SIGPIPE)
	for _, s := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT} {
		// nohup ignores one, and Notify would undo that.
		if !signal.Ignored(s) {
			signal.Notify(i.signals, s)
		}
	}
	i.hold.Lock() // a signal from here on finds temp
	defer i.hold.Unlock()
	go func() {
		s, ok := <-i.signals
		if !ok {
			return
		}
		i.hold.Lock()
		_ = os.RemoveAll(i.temp)
		tempdir.RemoveAll()
		if s == syscall.SIGQUIT {
			// Go prints what the process was doing.
			signal.Reset(s)
			_ = syscall.Kill(os.Getpid(), syscall.SIGQUIT)
			select {}
		}
		code := 1
		if n, ok := s.(syscall.Signal); ok {
			code = 128 + int(n)
		}
		os.Exit(code)
	}()
	var err error
	//golyze:ignore local/tempdir the goroutine above removes it
	if i.temp, err = os.MkdirTemp("", tempPrefix); err != nil {
		i.end()
		return nil, err
	}
	return i, nil
}

func (i *interruptible) end() {
	_ = os.RemoveAll(i.temp) // while a signal still finds it
	signal.Stop(i.signals)
	signal.Stop(i.pipes)
	close(i.signals)
}

// onceWriter writes each warning once: the runs of a command mostly warn of
// the same.
type onceWriter struct {
	mu   sync.Mutex // the parts of a run warn at any time
	w    io.Writer
	seen map[string]bool
}

func (w *onceWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.seen[string(p)] {
		return len(p), nil
	}
	w.seen[string(p)] = true
	return w.w.Write(p)
}
