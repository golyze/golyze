package engine

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

// LongAfter is how long a run takes before it says how far it is, and names at its
// end the rules that cost most. Only tests change it.
var LongAfter = 10 * time.Second

// progress says on w how far a run is that takes long.
type progress struct {
	w     io.Writer
	start time.Time

	mu          sync.Mutex
	done, total int
	next        *time.Timer
	pause       time.Duration
	stopped     bool
}

// startProgress returns nil, whose methods do nothing, for a run that is not to say it.
func startProgress(o Options, start time.Time) *progress {
	if !o.Progress || o.Part || o.Warn == nil {
		return nil
	}
	p := &progress{w: o.Warn, start: start, pause: LongAfter}
	p.mu.Lock() // next is set before tell reads it
	defer p.mu.Unlock()
	p.next = time.AfterFunc(LongAfter, p.tell)
	return p
}

// tell prints a line, and then the next one after twice the time, up to half a minute.
func (p *progress) tell() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return
	}
	after := time.Since(p.start).Round(LongAfter / 10)
	switch {
	case p.total == 0:
		fmt.Fprintf(p.w, "golyze: still loading the packages after %s\n", after)
	case p.done < p.total:
		fmt.Fprintf(p.w, "golyze: %d of %d packages done after %s, dependencies included\n", p.done, p.total, after)
	default:
		fmt.Fprintf(p.w, "golyze: finishing after %s\n", after)
	}
	p.next.Reset(p.pause)
	p.pause = min(2*p.pause, 3*LongAfter)
}

// set gives the number of packages that are done, and of all.
func (p *progress) set(done, total int) {
	if p != nil {
		p.mu.Lock()
		p.done, p.total = done, total
		p.mu.Unlock()
	}
}

// one tells of a package that is done.
func (p *progress) one() {
	if p != nil {
		p.mu.Lock()
		p.done++
		p.mu.Unlock()
	}
}

// stop ends the lines: none is written after it returns.
func (p *progress) stop() {
	if p != nil {
		p.mu.Lock()
		p.stopped = true
		p.next.Stop()
		p.mu.Unlock()
	}
}

// WriteLong says, of a run that took long, which rules cost the most of it.
func (t *Times) WriteLong(w io.Writer) error {
	if t == nil || t.took < LongAfter {
		return nil
	}
	table, err := t.Table(nil)
	if err != nil {
		return err
	}
	var all time.Duration
	for _, c := range table.Rules {
		all += c.CPU
	}
	for _, c := range table.Shared {
		all += c.CPU
	}
	// The rules are measured in the last part of the run. Their costs are CPU time, on
	// as many cores as they kept busy, and tell nothing of the time that went into
	// loading the packages.
	measured := max(1, t.took-max(t.loaded, LongAfter/2))
	cores := max(1, all.Seconds()/measured.Seconds())
	const most, share = 3, 0.05
	least := share * cores * (t.loaded + measured).Seconds()
	names := slices.SortedFunc(maps.Keys(table.Rules), func(a, b string) int {
		return cmp.Or(cmp.Compare(table.Rules[b].Saved, table.Rules[a].Saved), cmp.Compare(a, b))
	})
	names = slices.DeleteFunc(names, func(name string) bool { return table.Rules[name].Saved.Seconds() < least })
	var costs []string
	for _, name := range names[:min(most, len(names))] {
		costs = append(costs, fmt.Sprintf("%s %s", name, seconds(table.Rules[name].Saved)))
	}
	what := ""
	if len(costs) > 0 {
		what = "; about the CPU time that turning a rule off saves: " + strings.Join(costs, ", ")
	}
	_, err = fmt.Fprintf(w, "golyze: this run took %s%s; golyze run --no-cache --timing shows what each rule costs\n", seconds(t.took), what)
	return err
}

func seconds(d time.Duration) string {
	if d < 10*time.Second {
		return d.Round(100 * time.Millisecond).String()
	}
	return d.Round(time.Second).String()
}
