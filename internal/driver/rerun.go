package driver

import (
	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/load"
)

// Rerun runs analyzers again with other settings. Analyzers read their
// settings from variables, so a rerun starts when no analyzer of the run
// before it is left on any package.
type Rerun struct {
	// Prepare changes the settings. No analyzer runs meanwhile.
	Prepare func()
	// Analyzers lists the analyzers to run again on a root.
	Analyzers func(root *load.Package) []*analysis.Analyzer
}

// rerunCopy stands for an analyzer in one rerun, so that a package has a task
// and a result for each run of it.
type rerunCopy struct {
	orig  *analysis.Analyzer
	rerun int // see Diagnostic.Rerun
	// required are the copies of the requirements that run again too.
	required map[*analysis.Analyzer]*analysis.Analyzer
}

type rerunCopies struct {
	byCopy map[*analysis.Analyzer]*rerunCopy
	// run lists the copies that run on a root, each after those it requires.
	run map[*load.Package][]*analysis.Analyzer
}

func newRerunCopies(o Options) rerunCopies {
	out := rerunCopies{byCopy: map[*analysis.Analyzer]*rerunCopy{}, run: map[*load.Package][]*analysis.Analyzer{}}
	for i, rerun := range o.Reruns {
		copies := map[*analysis.Analyzer]*analysis.Analyzer{}
		var copyOf func(a *analysis.Analyzer) *analysis.Analyzer
		copyOf = func(a *analysis.Analyzer) *analysis.Analyzer {
			if c := copies[a]; c != nil {
				return c
			}
			c := *a
			// The facts are those of the first run.
			c.FactTypes = nil
			copies[a] = &c
			rc := &rerunCopy{orig: a, rerun: i + 1, required: map[*analysis.Analyzer]*analysis.Analyzer{}}
			out.byCopy[&c] = rc
			for _, r := range a.Requires {
				if o.RerunRequired[r] {
					rc.required[r] = copyOf(r)
				}
			}
			return &c
		}
		for _, p := range o.Roots {
			added := map[*analysis.Analyzer]bool{}
			var add func(c *analysis.Analyzer)
			add = func(c *analysis.Analyzer) {
				if added[c] {
					return
				}
				added[c] = true
				rc := out.byCopy[c]
				for _, r := range rc.orig.Requires {
					if rc.required[r] != nil {
						add(rc.required[r])
					}
				}
				out.run[p] = append(out.run[p], c)
			}
			for _, a := range rerun.Analyzers(p) {
				add(copyOf(a))
			}
		}
	}
	return out
}

// original is the analyzer that a stands for: itself, but for a copy of a
// rerun or of exactCopies.
func (n *node) original(a *analysis.Analyzer) *analysis.Analyzer {
	if rc := n.reruns[a]; rc != nil {
		return rc.orig
	}
	return n.exact.original(a)
}

// separateReruns returns a task for each rerun that prepares it, after every
// analyzer task of the run before and before every one of its own. tasks holds
// those of the first run, then those of each rerun.
func separateReruns(reruns []Rerun, tasks [][]*task) []*task {
	var out []*task
	for i, r := range reruns {
		prepare := &task{run: r.Prepare}
		prepare.after(tasks[i]...)
		prepare.after(out...)
		for _, t := range tasks[i+1] {
			t.after(prepare)
		}
		out = append(out, prepare)
	}
	return out
}
