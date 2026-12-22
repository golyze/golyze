package cli

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
)

// changedFlag is --changed or --changed=REV.
type changedFlag struct {
	set bool
	rev string
	// empty: a value was given, and it has nothing in it, as when a script
	// passes a variable that is not set.
	empty bool
}

func (f *changedFlag) String() string   { return f.rev }
func (f *changedFlag) IsBoolFlag() bool { return true }

func (f *changedFlag) Set(s string) error {
	// The flag package passes "true" for a flag without a value.
	f.set, f.rev, f.empty = true, s, s == ""
	if s == "true" {
		f.rev = ""
	}
	return nil
}

// comparison is the result of a run that reports only what a change added.
type comparison struct {
	reference changed.Reference
	// added and existing divide the findings on the working tree.
	added, existing []report.Issue
	errors          []error
	// before are the failures to analyze the state before the change, where
	// findings can be missing and so count as added.
	before []string
}

// summary is the last line of the output.
func (c *comparison) summary() string {
	shown := func(issues []report.Issue) int {
		n := 0
		for _, is := range issues {
			if is.Level != "shadow" {
				n++
			}
		}
		return n
	}
	return fmt.Sprintf("%d new since %s (%d existing not shown)", shown(c.added), c.reference.Name, shown(c.existing))
}

// runChanged lints the working tree and the state before the change, both
// whole and with the current configuration, and compares them. The targets
// only choose what is reported, so that code moved into them is known.
func runChanged(o engine.Options, since changedFlag) (*comparison, error) {
	if since.empty {
		return nil, &changed.ReferenceError{Msg: "--changed= needs a revision after the ="}
	}
	dir, err := filepath.EvalSymlinks(o.Dir)
	if err != nil {
		return nil, err
	}
	repo, err := changed.Open(dir)
	if err != nil {
		return nil, err
	}
	c := &comparison{}
	if c.reference, err = repo.Reference(since.rev); err != nil {
		return nil, err
	}
	warn := &warnings{w: o.Warn, reference: c.reference.Name, seen: map[string]bool{}}
	o.Warn = warn
	module, err := moduleOf(repo, dir)
	if err != nil {
		return nil, err
	}
	targets := engine.ResolveTargets(o)
	workspace, ok := repo.Workspace(dir)
	inWorkspace := func(module string) bool {
		rel, inRepo := repo.Rel(module)
		return inRepo && slices.Contains(workspace, filepath.Join(repo.Root, rel))
	}
	if ok && !inWorkspace(module) {
		module = "" // go lints none that the workspace leaves out
	}
	modules := []string{module}
	if module == "" && len(o.Patterns) > 0 {
		modules = workspace
	} else if module != "" {
		// A target can be in another module than dir.
		for _, p := range targets.Patterns() {
			from, _ := splitPattern(dir, p)
			m, err := moduleOf(repo, from)
			if err == nil && inWorkspace(m) && !slices.Contains(modules, m) {
				modules = append(modules, m)
			}
		}
	}
	o.Compare, o.Patterns = true, nil
	for _, m := range modules {
		o.Patterns = append(o.Patterns, below(dir, cmp.Or(m, dir)))
	}
	for _, p := range targets.Patterns() {
		if !slices.Contains(o.Patterns, p) {
			o.Patterns = append(o.Patterns, p)
		}
	}
	whole, wholeModules := slices.Clone(o.Patterns), modules
	now, err := engine.Run(o)
	for module == "" || len(modules) > 1 {
		// A module of the workspace can have no packages for this build.
		var ue *engine.UsageError
		if !errors.As(err, &ue) {
			break
		}
		n := len(o.Patterns)
		for i := len(modules) - 1; i >= 0; i-- {
			if p := o.Patterns[i]; names(ue.Patterns, p) && !names(targets.Patterns(), p) {
				o.Patterns, modules = slices.Delete(o.Patterns, i, i+1), slices.Delete(slices.Clone(modules), i, i+1)
			}
		}
		if len(o.Patterns) == n || n == 0 {
			break
		}
		now, err = engine.Run(o)
	}
	if err != nil {
		return nil, err
	}
	c.errors = now.Errors
	covered := map[report.Issue]bool{}
	for _, is := range now.Issues {
		ok, err := targets.Covers(is)
		if err != nil {
			return nil, err
		}
		if ok {
			covered[is] = true
		}
	}
	if len(covered) == 0 {
		return c, nil
	}
	findDiff := sync.OnceValues(func() (*changed.Diff, error) { return repo.Diff(c.reference) })
	var wg sync.WaitGroup
	wg.Go(func() { _, _ = findDiff() })
	defer wg.Wait()
	then, moved := o, move{}
	then.Patterns = whole
	for i, m := range wholeModules {
		mv, err := findMove(repo, c.reference, findDiff, m)
		switch {
		case err != nil:
			return nil, err
		case m == module:
			moved = mv // and dir with it
		default:
			// Not relative to dir, which can have been elsewhere.
			then.Patterns[i] = filepath.ToSlash(cmp.Or(mv.from, m)) + "/..."
		}
	}
	for i := len(wholeModules); i < len(then.Patterns) && module != ""; i++ {
		from, rest := splitPattern(dir, then.Patterns[i])
		if m, err := moduleOf(repo, from); err == nil && m != module {
			then.Patterns[i] = filepath.ToSlash(from) + rest
		}
	}
	before, tree, err := lintBefore(then, repo, c.reference, changed.Run{Dir: dir, Typed: o.Dir, Files: now.Files, Workspace: module == "" || len(wholeModules) > 1, Diff: findDiff}, moved, warn.before)
	if err != nil {
		return nil, fmt.Errorf("cannot lint the code at %s: %w", c.reference.Name, err)
	}
	defer tree.Close()
	diff, err := findDiff()
	if err != nil {
		return nil, err
	}
	c.before = before.Errors
	shown := func(issues []report.Issue) []report.Issue {
		issues = slices.DeleteFunc(issues, func(is report.Issue) bool { return !covered[is] })
		return (&report.Processor{UniqByLine: true}).Finish(issues)
	}
	added, existing := changed.Match(diff, tree, now.Issues, before.Issues)
	c.added, c.existing = shown(added), shown(existing)
	return c, nil
}

// warnings prints what the runs of a comparison warn of, each warning once:
// a rule that is slow on a package is mostly slow on both sides, and a run
// can be repeated.
type warnings struct {
	w         io.Writer
	reference string
	seen      map[string]bool
}

// Write is given one warning a call, by the run on the working tree.
func (w *warnings) Write(p []byte) (int, error) {
	if !w.seen[string(p)] {
		w.seen[string(p)] = true
		return w.w.Write(p)
	}
	return len(p), nil
}

// before prints a warning of a run on the state before the change.
func (w *warnings) before(warning string) {
	if !w.seen[warning] {
		w.seen[warning] = true
		fmt.Fprintf(w.w, "golyze: at %s: %s", w.reference, strings.TrimPrefix(warning, "golyze: "))
	}
}

// move is where a module was before the change, when the change moved it.
type move struct{ from, to string }

// before returns what a directory was before the change.
func (m move) before(dir string) string {
	rel, err := filepath.Rel(m.to, dir)
	if m.from == m.to || err != nil || !filepath.IsLocal(rel) {
		return dir
	}
	return filepath.Join(m.from, rel)
}

func findMove(repo *changed.Repo, ref changed.Reference, diff func() (*changed.Diff, error), module string) (move, error) {
	name, ok := repo.Rel(filepath.Join(module, "go.mod"))
	if !ok || repo.Has(ref, name) {
		return move{}, nil
	}
	d, err := diff()
	if err != nil {
		return move{}, err
	}
	from, err := repo.ModuleBefore(ref, d, module)
	if from == "" || err != nil {
		return move{}, err
	}
	return move{from: from, to: module}, nil
}

// moduleOf returns the directory of the module that dir is in, or "".
func moduleOf(repo *changed.Repo, dir string) (string, error) {
	for {
		mod := filepath.Join(dir, "go.mod")
		if _, err := os.Stat(mod); err == nil {
			if _, ok := repo.Rel(mod); !ok {
				return "", &changed.ReferenceError{Msg: fmt.Sprintf("--changed cannot compare a module whose go.mod is outside the git repository (%s)", mod)}
			}
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", nil
		}
		dir = parent
	}
}

// names reports whether a pattern is one of patterns.
func names(patterns []string, p string) bool {
	return slices.ContainsFunc(patterns, func(q string) bool { return path.Clean(q) == path.Clean(p) })
}

// splitPattern returns the directory that a package pattern starts from, for a
// run in dir, and what follows it. An import path starts from dir.
func splitPattern(dir, p string) (from, rest string) {
	if !filepath.IsAbs(p) && !strings.HasPrefix(p, ".") {
		return dir, p
	}
	if i := strings.Index(p, "..."); i >= 0 {
		i = strings.LastIndex(filepath.ToSlash(p[:i]), "/") + 1
		p, rest = p[:i], "/"+p[i:]
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p), rest
	}
	return filepath.Join(dir, p), rest
}

// below returns the pattern, for a run in dir, for the packages of a module.
func below(dir, module string) string {
	rel, err := filepath.Rel(dir, module)
	if err != nil {
		return filepath.ToSlash(module) + "/..."
	}
	switch rel = filepath.ToSlash(rel); {
	case rel == ".":
		return "./..."
	case rel != ".." && !strings.HasPrefix(rel, "../"):
		rel = "./" + rel
	}
	return rel + "/..."
}

// findings is what golyze internal-findings prints. While it runs it also
// prints values that hold only a Warning.
type findings struct {
	Warning string
	Issues  []report.Issue
	Errors  []string
	// Unmatched are the patterns that matched nothing, and Err is why the
	// run failed; with either there is no result.
	Unmatched []string
	Err       string
}

// lintBefore lints the state before the change in a golyze of its own,
// because linters, and the go command that they run, look at the working
// directory, and some keep what they found for the whole process.
func lintBefore(o engine.Options, repo *changed.Repo, ref changed.Reference, run changed.Run, moved move, warn func(string)) (*findings, *changed.Tree, error) {
	run.Was = moved.before(run.Dir)
	if o.CacheDir != "" {
		var err error
		if run.CacheDir, err = filepath.Abs(o.CacheDir); err != nil {
			return nil, nil, err
		}
	}
	tree, err := repo.Before(ref, run)
	if err != nil {
		return nil, nil, err
	}
	res, err := func() (*findings, error) {
		if !tree.Module() {
			return &findings{}, nil // the change made the module
		}
		var patterns []string
		for _, p := range o.Patterns {
			if p, ok := tree.Pattern(run.Was, p); ok {
				patterns = append(patterns, p)
			}
		}
		cfgDir, err := filepath.EvalSymlinks(o.Config.Dir)
		if err != nil {
			return nil, err
		}
		args := []string{findingsCommand.name, "-options-dir", o.Dir, "-config", o.Config.Path, "-config-dir", tree.Path(moved.before(cfgDir)), "-cache", tree.CacheDir, "-j", strconv.Itoa(o.Procs)}
		if o.Log != nil {
			args = append(args, "-v")
		}
		for len(patterns) > 0 {
			res, err := lintIn(tree, o.Log, warn, slices.Concat(args, []string{"--"}, patterns))
			if err != nil || len(res.Unmatched) == 0 {
				return res, err
			}
			// They name packages that the change added.
			left := slices.DeleteFunc(slices.Clone(patterns), func(p string) bool { return names(res.Unmatched, p) })
			if len(left) == len(patterns) {
				return nil, fmt.Errorf("%q match no packages", res.Unmatched)
			}
			patterns = left
		}
		return &findings{}, nil
	}()
	if err != nil {
		tree.Close()
		return nil, nil, err
	}
	return res, tree, nil
}

// lintIn runs golyze internal-findings in the tree.
func lintIn(tree *changed.Tree, log io.Writer, warn func(string), args []string) (*findings, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := tree.Command(exe, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if log != nil {
		cmd.Stderr = log
	}
	// Its standard input ends when this process does, however that ends.
	alive, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	defer func() { _ = alive.Close() }()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	var res findings
	out := json.NewDecoder(stdout)
	for err = out.Decode(&res); err == nil && res.Warning != ""; err = out.Decode(&res) {
		warn(tree.Original(res.Warning))
		res = findings{}
	}
	_, _ = io.Copy(io.Discard, stdout) // it must not wait to print more
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, tree.Original(stderr.String()))
	}
	if err != nil {
		return nil, err
	}
	if res.Err != "" {
		return nil, errors.New(tree.Original(res.Err))
	}
	for i := range res.Issues {
		res.Issues[i].Text = tree.Original(res.Issues[i].Text)
	}
	for i := range res.Errors {
		res.Errors[i] = tree.Original(res.Errors[i])
	}
	return &res, nil
}

// findingsCommand lints for runChanged, in the copy of a repository.
var findingsCommand = command{
	name:    "internal-findings",
	usage:   "golyze internal-findings [flags] [packages]",
	hidden:  true,
	maxArgs: anyArgs,
	setup: func(fs *flag.FlagSet) runFunc {
		cfgPath := fs.String("config", "", "configuration file; none is the default configuration")
		cfgDir := fs.String("config-dir", "", "directory that the configuration's globs are relative to")
		optionsDir := fs.String("options-dir", "", "directory that file names in options are relative to")
		cacheDir := fs.String("cache", "", "cache directory; none runs without a cache")
		procs := fs.Int("j", 0, "parallelism (0: GOMAXPROCS)")
		verbose := fs.Bool("v", false, "print phase timings to stderr")
		return func(inv invocation) int {
			changed.KeepLock()
			go func() {
				// Whoever waits for the findings is gone.
				_, _ = io.Copy(io.Discard, os.Stdin)
				os.Exit(3)
			}()
			linters.OptionsDir = *optionsDir
			// A Go rule can print to standard output, which is for the findings.
			os.Stdout = os.Stderr
			out := json.NewEncoder(inv.stdout)
			o := engine.Options{Patterns: inv.args, Procs: *procs, CacheDir: *cacheDir, Compare: true, ExamplesHold: true, Warn: warningEncoder{out}}
			if *verbose {
				o.Log = inv.stderr
			}
			var found findings
			if res, err := findingsOf(o, *cfgPath, *cfgDir); err != nil {
				found.Err = err.Error()
				var ue *engine.UsageError
				if errors.As(err, &ue) {
					found = findings{Unmatched: ue.Patterns}
				}
			} else {
				found.Issues = res.Issues
				for _, e := range res.Errors {
					found.Errors = append(found.Errors, e.Error())
				}
			}
			if err := out.Encode(found); err != nil {
				fmt.Fprintln(inv.stderr, "golyze:", err)
				return 3
			}
			return 0
		}
	},
}

// warningEncoder prints what a run warns of as findings.
type warningEncoder struct{ out *json.Encoder }

func (w warningEncoder) Write(p []byte) (int, error) {
	return len(p), w.out.Encode(findings{Warning: string(p)})
}

func findingsOf(o engine.Options, cfgPath, cfgDir string) (*engine.Result, error) {
	var err error
	if o.Dir, err = os.Getwd(); err != nil {
		return nil, err
	}
	if cfgPath != "" {
		o.Config, err = config.Load(cfgPath, engine.Presets)
	} else {
		o.Config, err = config.Default(cfgDir, engine.Presets)
	}
	if err != nil {
		return nil, err
	}
	o.Config.Dir = cfgDir
	return engine.Run(o)
}
