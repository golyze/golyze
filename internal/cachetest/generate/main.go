// Command generate looks for edits after which golyze reports something else
// with its cache than with an empty one. It makes many kinds of edits to each
// file and directory of the module in package cachetest, and compares after each
// edit and again after taking it back. The edits of one file or directory
// follow each other on the same cache, since some results are stale only after
// two edits. Those of the next one start with a new cache, since earlier edits
// can also hide what is stale.
//
// It takes minutes, so `just test` runs a fixed table instead, TestCachedEdits
// in internal/cli, where a case that this command finds belongs.
//
// It leaves out rules written in Go, whose binary takes seconds to build.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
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
	golyze, only string
	procs        int
	limit        time.Duration
}

func main() {
	var o options
	flag.StringVar(&o.golyze, "golyze", "", "the golyze to run (default: built from the source in the current directory)")
	flag.StringVar(&o.only, "run", "", "make only the edits whose names match this regular expression")
	flag.IntVar(&o.procs, "j", max(1, runtime.GOMAXPROCS(0)/2), "how many golyzes run at once")
	flag.DurationVar(&o.limit, "timeout", 30*time.Minute, "make no more edits after this long, and print what was found")
	flag.Parse()
	if err := run(o); err != nil {
		fmt.Fprintf(os.Stderr, "generate: %q\n", err.Error())
		os.Exit(1)
	}
}

func run(o options) error {
	ctx, cancel := context.WithTimeout(context.Background(), o.limit)
	defer cancel()
	if o.procs < 1 {
		return fmt.Errorf("-j is %d, and has to be at least 1", o.procs)
	}
	match, err := regexp.Compile(o.only)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "golyze-generate-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	golyze := filepath.Join(tmp, "golyze")
	if o.golyze == "" {
		build := exec.Command("go", "build", "-o", golyze, "./cmd/golyze")
		build.Stderr = os.Stderr
		if err := build.Run(); err != nil {
			return fmt.Errorf("go build: %w", err)
		}
	} else if golyze, err = filepath.Abs(o.golyze); err != nil {
		return err
	}
	module, inWorkspace := cachetest.Module(), cachetest.Module()
	inWorkspace["go.work"] = workspace
	var parts []*part
	count := 0
	add := func(files cachetest.Files, sequence []cachetest.Edit) {
		edits := slices.DeleteFunc(sequence, func(e cachetest.Edit) bool { return !match.MatchString(e.Name) })
		count += len(edits)
		for _, c := range configs() {
			if len(edits) > 0 {
				parts = append(parts, &part{golyze: golyze, tmp: tmp, files: files, config: c, edits: edits})
			}
		}
	}
	for _, sequence := range editsOf(module) {
		add(module, sequence)
	}
	add(inWorkspace, editsOfFile("go.work", workspace))
	if count == 0 {
		return fmt.Errorf("no edit matches %q", o.only)
	}
	var group sync.WaitGroup
	next := make(chan *part)
	for range o.procs {
		group.Go(func() {
			for p := range next {
				p.err = p.run(ctx)
			}
		})
	}
	for _, p := range parts {
		next <- p
	}
	close(next)
	group.Wait()

	var found []difference
	effective, errs, made, planned := map[string]bool{}, []error{}, 0, 0
	for _, p := range parts {
		made, planned = made+p.made, planned+len(p.edits)
		found, errs = append(found, p.found...), append(errs, p.err)
		for _, name := range p.effective {
			effective[name] = true
		}
	}
	n := print(found)
	if err := errors.Join(errs...); err != nil {
		return err
	}
	fmt.Printf("%d edits with %d configurations each. %d of the edits change what a run on an empty cache reports.\n", count, len(configs()), len(effective))
	if made < planned {
		return fmt.Errorf("the time was over after %d of %d edits, counted for each configuration", made, planned)
	}
	if n > 0 {
		return fmt.Errorf("%d edits after which the cache changes what golyze reports", n)
	}
	return nil
}

type config struct{ name, text, target string }

// configs are the one with many rules, and one for each rule alone.
func configs() []config {
	rules := slices.Concat(cachetest.Many, []string{
		"exhaustruct_v5/missing-struct-fields: error",
		"goheader/header-mismatch: { level: error, options: { template-path: header.txt } }",
		"godoclint/pkg-doc: error",
		"ineffassign/ineffectual-assignment: error",
	})
	list := []config{
		{"many rules", cachetest.ManyConfig(), "./..."},
		// Apart from "./...": where golyze asks the go command to match the
		// patterns, this one matches nothing, and golyze reports only that.
		{"./testdata/...", cachetest.Config(cachetest.Many[0]), "./testdata/..."},
	}
	for _, r := range rules {
		id, _, _ := strings.Cut(r, ":")
		list = append(list, config{id, cachetest.Config(r), "./..."})
	}
	return list
}

// part is the edits of one file or directory with one configuration.
type part struct {
	golyze, tmp string
	files       cachetest.Files
	config      config
	edits       []cachetest.Edit

	err       error
	made      int
	found     []difference
	effective []string // the edits that change what a fresh run reports
}

type difference struct {
	edit, step, config, diff string
	// alone says that it takes no edit before this one.
	alone bool
}

const edited, undone = "after the edit", "after taking it back"

func (p *part) run(ctx context.Context) error {
	var t *tree
	defer func() { t.remove() }()
	for _, e := range p.edits {
		if ctx.Err() != nil {
			return nil
		}
		p.made++
		if t == nil {
			var err error
			if t, err = p.newTree(); err != nil {
				return err
			}
		}
		diffs, err := t.try(e)
		if err != nil {
			return fmt.Errorf("%s, %s: %w", p.config.name, e.Name, err)
		}
		if t.effective {
			p.effective = append(p.effective, e.Name)
		}
		if len(diffs) == 0 {
			continue
		}
		// What is stale now would show after the edits that follow too.
		t.remove()
		if t, err = p.newTree(); err != nil {
			return err
		}
		again, err := t.try(e)
		if err != nil {
			return err
		}
		for step, diff := range diffs {
			p.found = append(p.found, difference{e.Name, step, p.config.name, diff, again[step] != ""})
		}
		t.remove()
		t = nil
	}
	return nil
}

// tree is the module with a cache that knows it as it is without an edit.
type tree struct {
	dir, cache string
	run        cachetest.Runner
	base       []string
	effective  bool // the last edit
}

func (p *part) newTree() (*tree, error) {
	dir, err := os.MkdirTemp(p.tmp, "tree-")
	if err != nil {
		return nil, err
	}
	files := maps.Clone(p.files)
	files[cachetest.Main+"/golyze.yaml"] = p.config.text
	if err := files.Write(filepath.Join(dir, "files")); err != nil {
		return nil, err
	}
	t := &tree{dir: dir, cache: filepath.Join(dir, "cache")}
	// Edits also break the module in ways that golyze hangs on.
	t.run = cachetest.Command{Exe: p.golyze, Dir: filepath.Join(dir, "files", cachetest.Main), Args: []string{p.config.target}, Limit: 20 * time.Second}.Run
	t.base, _ = t.run(t.cache)
	return t, nil
}

func (t *tree) remove() {
	if t != nil {
		_ = os.RemoveAll(t.dir)
	}
}

// try makes an edit and takes it back. It returns how the run after each step
// differs from one on an empty cache.
func (t *tree) try(e cachetest.Edit) (map[string]string, error) {
	undo, err := e.Apply(filepath.Join(t.dir, "files"))
	if err != nil {
		return nil, err
	}
	fresh := filepath.Join(t.dir, "fresh")
	runs := cachetest.Compare(t.cache, fresh, t.run)
	diffs := map[string]string{}
	if diff := runs.Diff(); diff != "" {
		diffs[edited] = diff
	}
	t.effective = cachetest.Runs{Cached: t.base, Fresh: runs.Fresh}.Diff() != ""
	if err := errors.Join(os.RemoveAll(fresh), undo()); err != nil {
		return nil, err
	}
	back, _ := t.run(t.cache)
	if diff := (cachetest.Runs{Cached: back, Fresh: t.base}).Diff(); diff != "" {
		diffs[undone] = diff
	}
	return diffs, nil
}

// print lists the differences by edit and returns the number of edits.
func print(found []difference) int {
	slices.SortStableFunc(found, func(a, b difference) int {
		return cmp.Or(cmp.Compare(a.edit, b.edit), cmp.Compare(a.step, b.step), cmp.Compare(a.diff, b.diff))
	})
	edits := map[string]bool{}
	for i, d := range found {
		edits[d.edit] = true
		if i > 0 && found[i-1].edit == d.edit && found[i-1].step == d.step && found[i-1].diff == d.diff && found[i-1].alone == d.alone {
			fmt.Printf("  the same with %s\n", d.config)
			continue
		}
		after := ""
		if !d.alone {
			after = ", only with the edits before it"
		}
		fmt.Printf("%s, %s%s, with %s:\n%s", d.edit, d.step, after, d.config, indent(d.diff))
	}
	return len(edits)
}

func indent(text string) string {
	var b strings.Builder
	for line := range strings.Lines(text) {
		b.WriteString("    " + line)
	}
	return b.String()
}
