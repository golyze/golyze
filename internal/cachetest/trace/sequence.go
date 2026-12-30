package main

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golyze/golyze/internal/cachetest"
)

// An op makes the change of a job, or takes back an earlier one of its sequence.
type op struct {
	job  job
	undo bool
}

func (o op) name() string {
	if o.undo {
		return "take back: " + o.job.m.name()
	}
	return o.job.m.name()
}

func namesOf(ops []op) string {
	var out []string
	for _, o := range ops {
		out = append(out, o.name())
	}
	return strings.Join(out, "; then ")
}

// sequenceOf draws 2 to 6 changes of one tree. Half of them are near another one,
// in its directory or at its path, where they are more likely to matter together.
func sequenceOf(r *rand.Rand, jobs []job) []op {
	var ops []op
	for n := 2 + r.IntN(5); len(ops) < n; {
		j := jobs[r.IntN(len(jobs))]
		if len(ops) > 0 {
			last := ops[r.IntN(len(ops))].job
			if r.IntN(4) == 0 {
				ops = append(ops, op{last, true})
				continue
			}
			near := slices.DeleteFunc(slices.Clone(jobs), func(j job) bool {
				return filepath.Dir(j.m.path) != filepath.Dir(last.m.path)
			})
			if r.IntN(2) == 0 && len(near) > 0 {
				j = near[r.IntN(len(near))]
			}
		}
		ops = append(ops, op{j, false})
	}
	return ops
}

// play runs golyze on its cache after each op, and returns the first after which a
// run on an empty cache reports something else, with the difference. An op that
// cannot be made, such as one below a file, is passed over. With only, just the
// last op is compared.
func (w *worker) play(ops []op, only bool) (failed int, diff string, err error) {
	w.drop()
	c, err := w.o.copyOf(ops[0].job.tree, w.tmp)
	if err != nil {
		return -1, "", err
	}
	defer func() { err = errors.Join(err, removeForbidden(c.dir)) }()
	c.run(c.cache)
	undos := map[string]func() error{}
	for i, o := range ops {
		name := o.job.m.name()
		if o.undo {
			if undo := undos[name]; undo != nil {
				_ = undo()
				delete(undos, name)
			}
		} else if undo, err := change(c.root, o.job.m); err == nil {
			undos[name] = undo
		}
		c.age()
		cached, _ := c.run(c.cache)
		if only && i < len(ops)-1 {
			continue
		}
		var fresh [2][]string
		for k := range fresh {
			dir := filepath.Join(c.dir, "fresh")
			fresh[k], _ = c.run(dir)
			if err := os.RemoveAll(dir); err != nil {
				return -1, "", err
			}
			if diff = (cachetest.Runs{Cached: cached, Fresh: fresh[k]}).Diff(); diff == "" {
				break
			}
		}
		if diff != "" && slices.Equal(fresh[0], fresh[1]) {
			return i, diff, nil
		}
	}
	return -1, "", nil
}

// shrink leaves out ops for as long as the last one still gives a difference.
func (w *worker) shrink(ops []op) ([]op, string, error) {
	_, diff, err := w.play(ops, true)
	if err != nil || diff == "" {
		return nil, "", err // it does not come again
	}
	for i := 0; i < len(ops); {
		less := slices.Delete(slices.Clone(ops), i, i+1)
		if len(less) == 0 {
			break
		}
		at, d, err := w.play(less, true)
		if err != nil {
			return nil, "", err
		}
		if at == len(less)-1 {
			ops, diff = less, d
		} else {
			i++
		}
	}
	return ops, diff, nil
}

func (w *worker) trySequence(ops []op) (string, error) {
	at, _, err := w.play(ops, false)
	if err != nil || at < 0 {
		return "", err
	}
	least, diff, err := w.shrink(ops[:at+1])
	if err != nil || least == nil {
		return "", err
	}
	return fmt.Sprintf("%s: %s:\n    %s", least[0].job.tree.name, namesOf(least), strings.ReplaceAll(strings.TrimSpace(diff), "\n", "\n    ")), nil
}

// runSequences draws sequences from the changes that give no known difference by
// themselves. The same seed and trees give the same ones.
func (o options) runSequences(jobs []job, tmp string) error {
	byTree := map[string][]job{}
	var names []string
	for _, j := range jobs {
		// After an error in another package, golyze can miss that a file lost its
		// permissions, which no editor or git does.
		if strings.HasPrefix(j.m.name(), "forbid ") || knownAs(j.tree.name, j.m.name(), "after it") >= 0 || knownAs(j.tree.name, j.m.name(), "after taking it back") >= 0 {
			continue
		}
		if byTree[j.tree.name] == nil {
			names = append(names, j.tree.name)
		}
		byTree[j.tree.name] = append(byTree[j.tree.name], j)
	}
	start, r := time.Now(), rand.New(rand.NewPCG(o.seed, 0))
	next := make(chan []op)
	var mu sync.Mutex
	var errs []error
	found, edits := map[string]int{}, 0
	var group sync.WaitGroup
	for range o.procs {
		group.Go(func() {
			w := &worker{o: o, tmp: tmp}
			for ops := range next {
				text, err := w.trySequence(ops)
				mu.Lock()
				if err != nil {
					errs = append(errs, err)
				} else if text != "" {
					found[text]++
				}
				edits += len(ops)
				mu.Unlock()
			}
		})
	}
	for i := range o.sequences {
		next <- sequenceOf(r, byTree[names[i%len(names)]])
	}
	close(next)
	group.Wait()
	for _, text := range slices.Sorted(maps.Keys(found)) {
		fmt.Printf("%s\n    found %d times\n", text, found[text])
	}
	fmt.Printf("%d sequences with %d edits in %s, from the seed %d. %d different shortest ones change what golyze reports.\n", o.sequences, edits, time.Since(start).Round(time.Second), o.seed, len(found))
	if len(found) > 0 {
		errs = append(errs, errors.New("the cache changes what golyze reports"))
	}
	return errors.Join(errs...)
}

// age makes what the last step wrote look like it was written some time ago, later
// than what the step before it wrote. golyze reads the text of a new file again,
// which would hide what its records leave out.
func (c *treeCopy) age() {
	c.steps++
	then := c.old.Add(time.Duration(c.steps) * time.Second)
	_ = filepath.WalkDir(c.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // a directory without the permission to read it
		}
		if fi, err := d.Info(); err == nil && d.Type()&fs.ModeSymlink == 0 && fi.ModTime().After(c.old.Add(30*time.Minute)) {
			_ = os.Chtimes(path, then, then)
		}
		return nil
	})
}

// removeForbidden removes dir, also when a change took the permissions of
// a directory in it. A process of the go command can still write there after the run, such
// as for telemetry once a change removed its setting, so it tries for a few seconds.
func removeForbidden(dir string) error {
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil && d != nil && d.IsDir() && os.Chmod(path, 0o755) == nil {
			return nil
		}
		return nil
	})
	var err error
	for range 20 {
		if err = os.RemoveAll(dir); err == nil {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return err
}
