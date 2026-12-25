package driver

import (
	"context"
	"math/big"
	"runtime"
	"runtime/pprof"
	"slices"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/together"
)

// Timer adds up what the analyzers cost in the runs that have it in
// Options.Timer, which all have the same Options.Analyzers.
type Timer struct {
	// From, when set, is when the timer starts, so that a run that ends before costs
	// nothing. A run of an analyzer that goes on then has its elapsed time as CPU time.
	From  time.Time
	mu    sync.Mutex
	works []*Work
	index map[workKey]*Work
}

// Work is the runs of an analyzer that the same analyzers of
// Options.Analyzers need.
type Work struct {
	// Analyzer is nil for what went through together.Run, which has a Name.
	Analyzer *analysis.Analyzer
	Name     string
	// For lists who needs the runs, Analyzer itself included when its
	// diagnostics are asked for. Without all of them, there are no such runs.
	For []*analysis.Analyzer
	// Elapsed and CPU are summed over the runs. CPU is that of the goroutine
	// that calls the analyzer; AddProfile adds that of the others.
	Elapsed, CPU time.Duration
	label        string
}

type workKey struct {
	a           *analysis.Analyzer
	name, users string
}

// Works returns what the runs so far cost.
func (t *Timer) Works() []*Work {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.works)
}

func (t *Timer) work(a *analysis.Analyzer, name string, users *big.Int, all []*analysis.Analyzer) *Work {
	t.mu.Lock()
	defer t.mu.Unlock()
	k := workKey{a, name, users.Text(62)}
	if w := t.index[k]; w != nil {
		return w
	}
	w := &Work{Analyzer: a, Name: name, label: strconv.Itoa(len(t.works))}
	for i, u := range all {
		if users.Bit(i) == 1 {
			w.For = append(w.For, u)
		}
	}
	if t.index == nil {
		t.index = map[workKey]*Work{}
	}
	t.index[k] = w
	t.works = append(t.works, w)
	return w
}

// timedPass is a pass being run with a Timer.
type timedPass struct {
	timer *Timer
	node  *node
	a     *analysis.Analyzer // what runs, which in a rerun is a copy
	ctx   context.Context    // has the labels of the pass
	// elapsed and cpu are what together counted apart.
	elapsed, cpu time.Duration
}

// on reports whether the timer has started.
func (t *Timer) on() bool { return t.From.IsZero() || !time.Now().Before(t.From) }

// timed returns run with its cost added to what a's runs on n are counted as.
func (t *Timer) timed(n *node, a *analysis.Analyzer, pass *analysis.Pass, run func(context.Context)) func(context.Context) {
	return func(ctx context.Context) {
		if !t.on() {
			start := time.Now()
			run(ctx)
			if t.on() {
				d := time.Since(start)
				t.add(n.works[a], d, d)
			}
			return
		}
		// The clock is the thread's, so the goroutine must stay on it.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		p := &timedPass{timer: t, node: n, a: a, ctx: ctx}
		defer together.Count(pass, p.together)()
		start, cpu := time.Now(), threadCPU()
		run(ctx)
		t.add(n.works[a], time.Since(start)-p.elapsed, threadCPU()-cpu-p.cpu)
	}
}

// together is the together.Counter of the pass: what run costs is needed by
// each of the analyzers that runs on the package.
func (p *timedPass) together(name string, analyzers []*analysis.Analyzer, run func()) {
	// Of a rerun, only what runs again in it.
	rerun := func(a *analysis.Analyzer) int {
		if rc := p.node.reruns[a]; rc != nil {
			return rc.rerun
		}
		return 0
	}
	plan, users := p.node.plan, new(big.Int)
	for a, w := range p.node.works {
		if rerun(a) == rerun(p.a) && slices.Contains(analyzers, p.node.original(a)) {
			for _, u := range w.For {
				users.SetBit(users, plan.bits[u], 1)
			}
		}
	}
	w := p.timer.work(nil, name, users, plan.all)
	start, cpu := time.Now(), threadCPU()
	pprof.Do(p.ctx, pprof.Labels(workLabel, w.label), func(context.Context) { run() })
	elapsed, used := time.Since(start), threadCPU()-cpu
	p.elapsed, p.cpu = p.elapsed+elapsed, p.cpu+used
	p.timer.add(w, elapsed, used)
}

func (t *Timer) add(w *Work, elapsed, cpu time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	w.Elapsed += elapsed
	w.CPU += cpu
}

// workPlan finds, per package, who needs each run of an analyzer.
type workPlan struct {
	timer *Timer
	all   []*analysis.Analyzer
	bits  map[*analysis.Analyzer]int
	// forFacts has, per analyzer with facts, which runs on every package for
	// them, those of all that need it on any.
	forFacts map[*analysis.Analyzer]*big.Int
	made     map[planKey]map[*analysis.Analyzer]*Work
}

// planKey is the list of analyzers that run on a package, by identity, and
// what is asked for there. Packages with the same list share it.
type planKey struct {
	run  **analysis.Analyzer
	n    int
	root bool
	sel  *Selection
}

func newWorkPlan(t *Timer, x *exactCopies, all []*analysis.Analyzer) *workPlan {
	p := &workPlan{timer: t, all: all, bits: map[*analysis.Analyzer]int{}, forFacts: map[*analysis.Analyzer]*big.Int{}, made: map[planKey]map[*analysis.Analyzer]*Work{}}
	for i, a := range all {
		p.bits[a] = i
		for _, f := range x.closure([]*analysis.Analyzer{a}) {
			if len(f.FactTypes) == 0 {
				continue
			}
			if p.forFacts[f] == nil {
				p.forFacts[f] = new(big.Int)
			}
			p.forFacts[f].SetBit(p.forFacts[f], i, 1)
		}
	}
	return p
}

// of returns the work that each analyzer of n.run belongs to. sel is the
// root's, nil when every analyzer is asked for there.
func (p *workPlan) of(n *node, sel *Selection) map[*analysis.Analyzer]*Work {
	k := planKey{&n.run[0], len(n.run), n.root, sel}
	if w := p.made[k]; w != nil {
		return w
	}
	asked := func(a *analysis.Analyzer) bool {
		if n.reruns[a] != nil {
			return true
		}
		return len(a.FactTypes) > 0 || n.root && (sel == nil || slices.Contains(sel.Analyzers, a))
	}
	users := map[*analysis.Analyzer]*big.Int{}
	for _, a := range n.run {
		users[a] = new(big.Int)
		if f := p.forFacts[a]; f != nil {
			users[a].Set(f)
		}
		if i, ok := p.bits[n.original(a)]; ok && asked(a) {
			users[a].SetBit(users[a], i, 1)
		}
	}
	works := map[*analysis.Analyzer]*Work{}
	// n.run has what an analyzer requires before it.
	for _, a := range slices.Backward(n.run) {
		needs := users[a]
		for _, r := range a.Requires {
			if u := users[n.requirement(a, r)]; u != nil {
				u.Or(u, needs)
			}
		}
		orig := n.original(a)
		if o := n.copyOf[a]; o != nil {
			users[o].Or(users[o], needs)
			orig = o
		}
		works[a] = p.timer.work(orig, orig.Name, needs, p.all)
	}
	p.made[k] = works
	return works
}

// threadCPU is the CPU time of the calling thread.
func threadCPU() time.Duration {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_THREAD_CPUTIME_ID, &ts); err != nil {
		return 0
	}
	return time.Duration(ts.Nano())
}
