// Command trace looks for files that decide what golyze reports and that its
// cache does not know of. It lints some trees below strace, which tells every path
// that golyze and the processes it starts read, looked for or listed. It then
// changes what is at each path, and compares a run on the cache from before
// with one on an empty cache, after the change and after it is taken back.
//
// The command generate next to it makes edits that someone thought of. Here the
// paths come from the system, so one that nobody thought of is changed too.
//
// It needs Linux, strace, and a user other than root, whom no permission stops.
package main

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golyze/golyze/internal/cachetest"
)

type options struct {
	golyze, configName string
	source             string
	only, onlyTree     *regexp.Regexp
	procs              int
	sequences          int
	sample             int
	goCaches           []string
	seed               uint64
	verbose            bool
}

func main() {
	var o options
	var only, onlyTree string
	flag.StringVar(&o.golyze, "golyze", "", "the golyze to run")
	flag.StringVar(&o.configName, "config", ".golyze.yaml", "the name of its configuration files, which old versions call golyze.yaml")
	flag.StringVar(&o.source, "source", "", "the source that the golyze was built from, to lint a tree with a Go rule too, for which golyze builds itself")
	flag.StringVar(&only, "run", "", "make only the changes whose names match this regular expression")
	flag.StringVar(&onlyTree, "tree", "", "lint only the trees whose names match this regular expression")
	flag.IntVar(&o.procs, "j", runtime.GOMAXPROCS(0), "how many golyzes run at once")
	flag.IntVar(&o.sequences, "sequences", 0, "instead of each change alone, make this many random sequences of them, and shorten those that give a difference")
	flag.IntVar(&o.sample, "sample", 1, "make only one in this many of the changes, and with another -seed others")
	flag.Uint64Var(&o.seed, "seed", 1, "what the sequences and the sample are drawn from")
	flag.BoolVar(&o.verbose, "v", false, "print the paths")
	flag.Parse()
	if o.sample < 1 || o.sample > 1 && o.sequences > 0 {
		fmt.Fprintln(os.Stderr, "trace: -sample takes a number from 1, and does not go with -sequences")
		os.Exit(2)
	}
	o.only, o.onlyTree = regexp.MustCompile(only), regexp.MustCompile(onlyTree)
	if err := run(o); err != nil {
		fmt.Fprintf(os.Stderr, "trace: %q\n", err.Error())
		os.Exit(1)
	}
}

type job struct {
	use  use
	tree tree
	m    mutation
}

type result struct {
	job
	step, diff string
	// unsteady: another copy of the tree, or another run on an empty cache, differs.
	unsteady bool
}

func run(o options) error {
	if os.Getuid() == 0 {
		return errors.New("root can read a file without the permission, so run it as another user")
	}
	tmp, err := os.MkdirTemp("", "golyze-trace-")
	if err != nil {
		return err
	}
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if o.goCaches, err = goCaches(); err != nil {
		return err
	}
	all := trees()
	if o.source != "" {
		t, err := goRulesTree(o.source)
		if err != nil {
			return err
		}
		all = append(all, t)
	}
	var jobs []job
	for _, t := range all {
		if !o.onlyTree.MatchString(t.name) {
			continue
		}
		found, err := o.plan(t, tmp)
		if err != nil {
			return fmt.Errorf("%s: %w", t.name, err)
		}
		jobs = append(jobs, found...)
	}
	if o.sequences > 0 {
		return o.runSequences(jobs, tmp)
	}
	planned := len(jobs)
	jobs = sampleOf(jobs, o.sample, o.seed)
	start := time.Now()
	next, results := make(chan job), make([][]result, o.procs)
	errs := make([]error, o.procs)
	var group sync.WaitGroup
	for i := range o.procs {
		group.Go(func() {
			w := &worker{o: o, tmp: tmp}
			defer w.drop()
			for j := range next {
				if errs[i] == nil {
					var found []result
					found, errs[i] = w.try(j)
					results[i] = append(results[i], found...)
				}
			}
		})
	}
	// Neighbors of one tree go to one worker as often as not, which then
	// keeps its copy of the tree.
	for _, j := range jobs {
		next <- j
	}
	close(next)
	group.Wait()
	found := slices.Concat(results...)
	slices.SortFunc(found, func(a, b result) int {
		return cmp.Or(cmp.Compare(a.tree.name, b.tree.name), cmp.Compare(a.m.path, b.m.path), cmp.Compare(a.m.what, b.m.what), cmp.Compare(a.step, b.step))
	})
	paths, unsteady, seen := map[string]bool{}, 0, map[int]int{}
	for _, r := range found {
		if r.unsteady {
			unsteady++
			if o.verbose {
				fmt.Printf("unsteady: %s: %s, %s\n", r.tree.name, r.m.name(), r.step)
			}
			continue
		}
		if i := knownAs(r.tree.name, r.m.name(), r.step); i >= 0 {
			seen[i]++
			continue
		}
		paths[r.tree.name+": "+r.m.path] = true
		fmt.Printf("%s: %s, %s (%s):\n    %s\n", r.tree.name, r.m.name(), r.step, r.use, strings.ReplaceAll(strings.TrimSpace(r.diff), "\n", "\n    "))
	}
	fmt.Printf("%d of %d changes in %s. At %d paths, the cache changes what golyze reports, in %d runs. %d more differences did not come again.\n", len(jobs), planned, time.Since(start).Round(time.Second), len(paths), len(found)-unsteady, unsteady)
	for i, k := range known {
		if seen[i] > 0 {
			fmt.Printf("known, after %d changes: %s: %s: %s\n", seen[i], k.tree, k.change, k.why)
		} else if o.only.String() == "" && o.sample == 1 && slices.ContainsFunc(jobs, func(j job) bool { return j.tree.name == k.tree }) {
			errs = append(errs, fmt.Errorf("a known difference is gone, so take it out of known.go: %s: %s, %s", k.tree, k.change, k.step))
		}
	}
	if len(paths) > 0 {
		errs = append(errs, errors.New("the cache changes what golyze reports"))
	}
	return errors.Join(errs...)
}

// sampleOf returns one in n of the jobs. The seeds from 0 to n-1 together give all.
// Neighbors, which are the changes at one path, go to different samples.
func sampleOf(jobs []job, n int, seed uint64) []job {
	var out []job
	for i, j := range jobs {
		if uint64(i)%uint64(n) == seed%uint64(n) {
			out = append(out, j)
		}
	}
	return out
}

// goCaches returns the settings for the go command's own caches. By default they
// are in the home directory, which is a part of each tree: go would then fill them
// anew for each, and the changes would be made to thousands of modules in them.
func goCaches() ([]string, error) {
	names := []string{"GOCACHE", "GOMODCACHE", "GOPATH"} // pkg/sumdb is in the last
	out, err := exec.Command("go", append([]string{"env"}, names...)...).Output()
	if err != nil {
		return nil, fmt.Errorf("go env: %w", err)
	}
	dirs := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(dirs) != len(names) {
		return nil, fmt.Errorf("go env: %q", out)
	}
	for i := range names {
		names[i] += "=" + dirs[i]
	}
	return names, nil
}

// plan lints a tree below strace and returns the changes to make.
func (o options) plan(t tree, tmp string) ([]job, error) {
	c, err := o.copyOf(t, tmp)
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(c.dir) }()
	cmd := exec.Command(o.golyze, append([]string{"run", "--format", "text"}, c.cmd.Args...)...)
	cmd.Dir, cmd.Env = c.cmd.Dir, append(append(os.Environ(), c.cmd.Env...), "GOWORK=", "GOLYZE_CACHE="+c.cache)
	uses, err := traced(cmd, tmp)
	if err != nil {
		return nil, err
	}
	in := below(c.root, uses)
	base, _ := c.run(c.cache)
	if slices.ContainsFunc(base, func(line string) bool { return strings.Contains(line, "unknown linter") }) {
		fmt.Printf("%s: left out, since this golyze does not have the rules: %q\n", t.name, base)
		return nil, nil
	}
	if t.goRules && !slices.ContainsFunc(base, func(line string) bool { return strings.Contains(line, "(local/") }) {
		return nil, fmt.Errorf("golyze does not run the Go rule: %q", base)
	}
	maps.DeleteFunc(in, func(rel string, _ use) bool {
		// The go command counts its runs there, and reads nothing for a build.
		return strings.HasPrefix(rel, "home/.config/go/telemetry")
	})
	var jobs []job
	seen := map[string]bool{}
	for _, rel := range slices.Sorted(maps.Keys(in)) {
		if o.verbose {
			fmt.Printf("%s: %s %s\n", t.name, in[rel], rel)
		}
		for _, m := range mutations(c.root, rel, in[rel], o.configName) {
			// golyze cannot start in a directory that it may not enter.
			if m.name() != "forbid m" && !seen[m.name()] && o.only.MatchString(m.name()) {
				seen[m.name()] = true
				jobs = append(jobs, job{in[rel], t, m})
			}
		}
	}
	fmt.Printf("%s: %d paths, %d changes. Before them, golyze reports %q\n", t.name, len(in), len(jobs), base)
	if o.verbose {
		fmt.Printf("%s: outside: %s\n", t.name, strings.Join(outside(c.root, uses), ", "))
	}
	return jobs, nil
}

// treeCopy is a tree on disk with a cache.
type treeCopy struct {
	name, dir, root, cache string
	cmd                    cachetest.Command
	base                   []string
	steps                  int
	old                    time.Time // when its files were written, as their times say
}

func (o options) copyOf(t tree, tmp string) (*treeCopy, error) {
	dir, err := os.MkdirTemp(tmp, "tree-")
	if err != nil {
		return nil, err
	}
	c := &treeCopy{name: t.name, dir: dir, root: filepath.Join(dir, "files"), cache: filepath.Join(dir, "cache")}
	files := maps.Clone(t.files)
	files["m/"+o.configName] = t.config
	// Or go starts a process that still writes there while the tree is removed.
	files["home/.config/go/telemetry/mode"] = "off"
	if err := files.Write(c.root); err != nil {
		return nil, err
	}
	for from, to := range t.links {
		if err := os.Symlink(to, filepath.Join(c.root, from)); err != nil {
			return nil, err
		}
	}
	// golyze reads the text of a file that was written just before the run, as
	// its times can hide an edit. In a new tree that hides what they do not show.
	old := time.Now().Add(-time.Hour)
	c.old = old
	if err := filepath.WalkDir(c.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&fs.ModeSymlink != 0 {
			return err
		}
		return os.Chtimes(path, old, old)
	}); err != nil {
		return nil, err
	}
	env := append([]string{"HOME=" + filepath.Join(c.root, "home"), "XDG_CONFIG_HOME=", "GOMAXPROCS=2"}, o.goCaches...)
	if !t.cgo {
		// golyze ships what it knows of the standard library for this build, and
		// would compute it again in each run on an empty cache for others.
		env = append(env, "GOARCH=amd64", "CGO_ENABLED=0")
	}
	for _, e := range t.env {
		env = append(env, strings.ReplaceAll(e, "%s", c.root))
	}
	targets := t.targets
	if targets == nil {
		targets = []string{"./..."}
	}
	limit := 20 * time.Second
	if t.goRules {
		limit = 3 * time.Minute // golyze builds itself
	}
	c.cmd = cachetest.Command{Exe: o.golyze, Dir: filepath.Join(c.root, "m"), Env: env, Args: targets, Limit: limit}
	return c, nil
}

// duration matches the lines about a slow run, which depend on the machine.
var duration = regexp.MustCompile(`^golyze: (\d+ of \d+ packages done after|this run took) `)

func (c *treeCopy) run(cache string) ([]string, string) {
	lines, log := c.cmd.Run(cache)
	return slices.DeleteFunc(lines, duration.MatchString), log
}

type worker struct {
	o    options
	tmp  string
	copy *treeCopy
}

func (w *worker) drop() {
	if w.copy != nil {
		_ = removeForbidden(w.copy.dir)
		w.copy = nil
	}
}

func (w *worker) try(j job) ([]result, error) {
	found, err := w.once(j)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	// Without what the changes before this one left in the cache, and only when
	// two runs on an empty cache agree: some rules find something else each time.
	w.drop()
	again, err := w.once(j)
	w.drop()
	if err != nil {
		return nil, err
	}
	for i := range found {
		found[i].unsteady = !slices.ContainsFunc(again, func(r result) bool { return r.step == found[i].step && !r.unsteady })
	}
	return found, nil
}

func (w *worker) once(j job) ([]result, error) {
	if w.copy == nil || w.copy.name != j.tree.name {
		w.drop()
		c, err := w.o.copyOf(j.tree, w.tmp)
		if err != nil {
			return nil, err
		}
		w.copy = c
		c.base, _ = c.run(c.cache)
	}
	c := w.copy
	undo, err := change(c.root, j.m)
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", j.tree.name, j.m.name(), err)
	}
	c.age()
	var out []result
	compare := func(step string, cached []string, fresh func() ([]string, error)) error {
		want, err := fresh()
		if err != nil {
			return err
		}
		diff := cachetest.Runs{Cached: cached, Fresh: want}.Diff()
		if diff == "" {
			return nil
		}
		want2, err := fresh()
		out = append(out, result{job: j, step: step, diff: diff, unsteady: !slices.Equal(want, want2)})
		return err
	}
	onEmpty := func() ([]string, error) {
		dir := filepath.Join(c.dir, "fresh")
		lines, _ := c.run(dir)
		return lines, os.RemoveAll(dir)
	}
	cached, _ := c.run(c.cache)
	if err := errors.Join(compare("after it", cached, onEmpty), undo()); err != nil {
		return nil, fmt.Errorf("%s: %s: %w", j.tree.name, j.m.name(), err)
	}
	c.age()
	back, _ := c.run(c.cache)
	if slices.Equal(back, c.base) {
		return out, nil
	}
	return out, compare("after taking it back", back, onEmpty)
}

// change makes a mutation. What was at the path is copied back afterwards, with
// a new modification time as an editor and git give it.
func change(root string, m mutation) (undo func() error, err error) {
	at := filepath.Join(root, filepath.FromSlash(m.path))
	info, err := os.Lstat(at)
	switch {
	case err != nil:
		top := at
		for dir := filepath.Dir(at); len(dir) > len(root); dir = filepath.Dir(dir) {
			if _, err := os.Lstat(dir); err == nil {
				break
			}
			top = dir
		}
		undo = func() error { return os.RemoveAll(top) }
	case info.IsDir():
		undo = func() error { return os.Chmod(at, info.Mode().Perm()) }
	case info.Mode().IsRegular():
		old, err := os.ReadFile(at)
		if err != nil {
			return nil, err
		}
		undo = func() error {
			if err := os.RemoveAll(at); err != nil {
				return err
			}
			return os.WriteFile(at, old, info.Mode().Perm())
		}
	default:
		to, err := os.Readlink(at)
		if err != nil {
			return nil, err
		}
		undo = func() error { return os.Symlink(to, at) }
	}
	return undo, m.apply(at)
}
