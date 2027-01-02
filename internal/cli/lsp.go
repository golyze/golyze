package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/lsp"
	"github.com/golyze/golyze/internal/memory"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/tempdir"
)

var lspCommand = command{
	name:   "lsp",
	usage:  "golyze lsp",
	about:  "Show the findings in an editor, as a language server",
	server: true,
	setup: func(*flag.FlagSet) runFunc {
		return func(inv invocation) int {
			started := engine.BinaryID()
			lint := func(ctx context.Context, r lsp.Request, fixes bool) (*lspResult, error) {
				// The new one could read the request in another way.
				if engine.BinaryID() != started {
					return nil, errors.New("golyze was updated or removed while the editor was running; restart the language server")
				}
				return checkForEditor(ctx, r, fixes)
			}
			return lsp.Serve(lsp.Options{
				In: os.Stdin, Out: inv.stdout, Version: version(),
				Check: func(ctx context.Context, r lsp.Request) (*lsp.Result, error) {
					res, err := lint(ctx, r, false)
					if err != nil {
						return nil, err
					}
					return &res.Result, nil
				},
				Fix: func(ctx context.Context, r lsp.FixRequest) (*lsp.FixResult, error) {
					return fixForEditor(r, func(edited map[string][]byte) (*passResult, error) {
						pass := r.Request
						pass.Edited = edited
						res, err := lint(ctx, pass, true)
						if err != nil {
							return nil, err
						}
						return res.Pass, nil
					})
				},
			})
		}
	},
}

// lspRequest is what golyze internal-lsp-check reads.
type lspRequest struct {
	passFiles
	// Fixes asks for Pass in place of the findings.
	Fixes bool
}

// lspResult is what it prints. While it runs it also prints values that hold
// only a Warning.
type lspResult struct {
	Warning string
	lsp.Result
	Pass *passResult
	Err  string
}

func (r *lspResult) warning() string { return r.Warning }

// slow is nil: an editor does not show that a check in the background took long.
func (r *lspResult) slow() *memory.Slow { return nil }

// checkForEditor lints a module in a golyze of its own, because linters and Go
// rules keep what they found for the whole process, and can hang or crash it.
func checkForEditor(ctx context.Context, r lsp.Request, fixes bool) (*lspResult, error) {
	if err := r.Allowed(r.Edited); err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	// The other golyze makes it, and removes it also when this one is gone.
	base, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return nil, err
	}
	temp := filepath.Join(base, tempPrefix+rand.Text())
	defer tempdir.Remove(temp)
	cmd := exec.CommandContext(ctx, exe, lspCheckCommand.name)
	cmd.Dir = r.Dir
	// The go command and the C compiler leave their files when they are killed.
	cmd.Env = append(cmd.Environ(), "TMPDIR="+temp, "GOTMPDIR="+temp, memory.Beside())
	ownGroup(cmd)
	defer endGroup(cmd)
	log := &firstBytes{left: 8 << 10}
	res, err := readResult[lspResult](cmd, lspRequest{passFiles{Edited: r.Edited, Temp: temp}, fixes}, log, r.Warn)
	switch {
	case err == nil && res.Err != "":
		err = errors.New(res.Err)
		fallthrough
	case err != nil:
		return nil, &lsp.OutputError{Err: err, Output: printableLines(string(bytes.TrimSpace(log.b)), "  ")}
	}
	return res, nil
}

// firstBytes keeps the start of what a process prints: a Go rule can print
// without end.
type firstBytes struct {
	b    []byte
	left int
}

func (w *firstBytes) Write(p []byte) (int, error) {
	n := min(len(p), w.left)
	w.b, w.left = append(w.b, p[:n]...), w.left-n
	return len(p), nil
}

// lspCheckCommand lints a module as golyze run does there, for golyze lsp.
var lspCheckCommand = command{
	name:   "internal-lsp-check",
	usage:  "golyze internal-lsp-check",
	hidden: true,
	setup: func(fs *flag.FlagSet) runFunc {
		inFD := fs.Int("in", 0, "file descriptor to read the request from, and whose end ends this process")
		outFD := fs.Int("out", 1, "file descriptor to write the result to")
		return func(inv invocation) int {
			start := time.Now()
			in, results := pipes(*inFD, *outFD)
			var req lspRequest
			var temp sync.Mutex
			others := newGolyzeGroup()
			// It keeps the lock, so that nobody makes the directory after it.
			gone := func() {
				temp.Lock()
				others.end()
				endCommands()
				if req.check() == nil {
					tempdir.Remove(req.Temp)
				}
			}
			// Before gone can run, which sends the signal to this process too.
			stopped := stopSignal()
			err := readInput(in, &req, gone)
			if err == nil {
				err = req.check()
			}
			if err == nil {
				go func() { <-stopped; gone(); endSelf() }()
				temp.Lock()
				err = os.MkdirAll(req.Temp, 0o700) // can be there from an init function
				temp.Unlock()
			}
			if err != nil {
				printError(inv.stderr, err)
				return 2
			}
			// Once gone has begun, this process ends there.
			defer func() { temp.Lock(); tempdir.Remove(req.Temp) }()
			out := json.NewEncoder(results)
			res, err := lintForEditor(req, others, inv.stderr, &lspWarnings{out: out})
			if err != nil {
				res = &lspResult{Err: req.printable(err.Error())}
			}
			if err := out.Encode(res); err != nil {
				printError(inv.stderr, err)
				return 2
			}
			if dir := cache.DefaultDir(); dir != "" {
				cache.Trim(dir, trimBudget(time.Since(start)))
			}
			return 0
		}
	},
}

// printable is printableLines of a message, which can name an unsaved file by
// where the run has its text.
func (r *lspRequest) printable(text string) string {
	placed := regexp.MustCompile(regexp.QuoteMeta(r.Temp) + `/golyze-fix-\d+`)
	return printableLines(placed.ReplaceAllString(text, ""), "  ")
}

type lspWarnings struct {
	mu  sync.Mutex // the parts of a run warn at any time
	out *json.Encoder
}

func (w *lspWarnings) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(p), w.out.Encode(lspResult{Warning: string(bytes.TrimSpace(p))})
}

func findingOf(is report.Issue) lsp.Finding {
	f := lsp.Finding{File: is.Pos.Filename, Line: is.Pos.Line, Column: is.Pos.Column, EndLine: is.End.Line, EndColumn: is.End.Column, Level: is.Level, Rule: is.Rule, Message: is.Message()}
	if is.Note != "" {
		f.Message += "\n" + is.Note
	}
	// With a Source, a //line directive shows it elsewhere than the comment belongs.
	f.CanIgnore = is.Source.Filename == "" && (is.Rule == linters.ForeignSuppression || !report.AboutGolyze(is.Linter, is.Rule))
	if fx := is.Fix(); fx != nil {
		f.Fix = config.FixSuggestion
		if fx.Safe {
			f.Fix = config.FixSafe
		}
	}
	return f
}

func lintForEditor(req lspRequest, others *golyzeGroup, stderr, warn io.Writer) (*lspResult, error) {
	dir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	lookup, err := configs("")
	if err != nil {
		return nil, err
	}
	run, err := engine.Run(engine.Options{
		Dir: dir, Configs: lookup, CacheDir: cache.DefaultDir(), Warn: warn, Golyzes: &golyzes{stderr: stderr, group: others},
		Baseline: true, Listed: true, Edited: req.Edited, LeaveOutUnbuilt: true, SkipUnread: true, TempDir: req.Temp, Fixes: true,
	})
	if err != nil {
		return nil, err
	}
	if req.Fixes {
		return &lspResult{Pass: newPassResult(run)}, nil
	}
	res := &lspResult{Result: lsp.Result{LeftOut: run.LeftOut}}
	for _, is := range run.Issues {
		// A language server for Go shows the errors of the type checker itself.
		if is.Linter == "typecheck" || is.Level == config.Shadow.String() {
			continue
		}
		f := findingOf(is)
		if removesID(is) && req.Edited[f.File] != nil {
			f.Fix = ""
		}
		res.Findings = append(res.Findings, f)
	}
	untyped, typed := map[string]bool{}, false
	for _, p := range run.Listed {
		if p.Root {
			if p.Untyped {
				untyped[p.Dir] = true
			} else {
				typed = true
			}
		}
	}
	res.Unanalyzed, res.Untyped = len(untyped), run.Untyped
	// The rules about go.mod run with every package, so their findings are
	// missing only when no package was analyzed.
	if len(untyped) > 0 && !typed {
		res.Untyped = append(res.Untyped, filepath.Join(dir, "go.mod"))
	}
	for _, e := range run.Errors {
		res.fail(e, req.printable(e.Error()))
	}
	return res, nil
}

// fail adds an error of the run, with its text for the user.
func (r *lspResult) fail(err error, text string) {
	switch _, source := errors.AsType[*driver.SourceError](err); {
	case !source:
		r.Failures = append(r.Failures, text)
	case errors.Is(err, fs.ErrNotExist):
		r.Gone = append(r.Gone, text)
	default:
		r.Unread = append(r.Unread, text)
	}
}
