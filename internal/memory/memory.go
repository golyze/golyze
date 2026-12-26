// Package memory decides how much memory a run may use before Go collects garbage.
//
// A run allocates its whole working set up front and keeps most of it to the end, so
// collecting in proportion to the heap frees little for a third of the CPU time.
// golyze collects only past a limit. A run that needs more than the limit would spend
// most of its time collecting, so it is raised then, as far as the machine allows.
package memory

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Limit is what a run starts with, and may always use.
const Limit = 3 << 30

const (
	// often is the share of the CPU time above which collecting is too much.
	often = 0.3
	// long is how long a process runs before it is worth a line that it was slow.
	long = 5 * time.Second
	// maximumEnv tells a process that golyze starts how far it may go, in bytes.
	maximumEnv = "GOLYZE_INTERNAL_MEMORY"
)

// Slow says that a process spent much of its time collecting garbage, at the most
// memory that it may use.
type Slow struct {
	Percent int
	Limit   int64
}

func (s Slow) String() string {
	return fmt.Sprintf("slow: %d%% of the CPU time went into freeing memory, because the run needs more than the %s it may use; GOGC=off with GOMEMLIMIT=<n>GiB gives it more", s.Percent, inGiB(s.Limit))
}

func inGiB(n int64) string {
	return strings.TrimSuffix(strconv.FormatFloat(float64(n)/(1<<30), 'f', 1, 64), ".0") + " GiB"
}

// State describes the use of memory so far, for a log.
func State() string {
	if process == nil {
		return "the collector is as GOGC and GOMEMLIMIT set it"
	}
	s := read()
	process.mu.Lock()
	defer process.mu.Unlock()
	return fmt.Sprintf("%.0f%% of the CPU time went into freeing memory; the limit is %s, and could be %s", 100*s.collecting/max(s.busy, 0.001), inGiB(process.limit), inGiB(process.maximum))
}

// sample is what the runtime says after a collection: the CPU time since the process
// started, without that of idle processors, how much of it went into collecting, and
// what is in use.
type sample struct {
	busy, collecting float64
	live             int64
}

func read() sample {
	s := []metrics.Sample{
		{Name: "/cpu/classes/total:cpu-seconds"}, {Name: "/cpu/classes/idle:cpu-seconds"},
		{Name: "/cpu/classes/gc/total:cpu-seconds"}, {Name: "/gc/heap/live:bytes"},
	}
	metrics.Read(s)
	return sample{busy: s[0].Value.Float64() - s[1].Value.Float64(), collecting: s[2].Value.Float64(), live: int64(s[3].Value.Uint64())}
}

// keeper has the limit of a process.
type keeper struct {
	mu             sync.Mutex
	limit, maximum int64
	// whole is the maximum of a process that lints alone.
	whole int64
	last  sample
	// hot counts the collections in a row that took too much.
	hot int
}

// collected takes note of a collection, and returns the limit when it raised it, or 0.
func (k *keeper) collected(s sample) int64 {
	k.mu.Lock()
	defer k.mu.Unlock()
	busy, collecting := s.busy-k.last.busy, s.collecting-k.last.collecting
	if k.last = s; busy <= 0 {
		return 0 // the runtime counts at the end of a collection
	}
	if collecting <= often*busy {
		k.hot = 0
		return 0
	}
	if k.hot++; k.hot < 2 || 2*s.live <= k.limit || k.limit >= k.maximum {
		return 0
	}
	k.hot = 0
	k.limit = min(k.maximum, s.live/2*5)
	return k.limit
}

// slow says whether the process, which ran for so long, had too little memory.
func (k *keeper) slow(s sample, ran time.Duration) *Slow {
	k.mu.Lock()
	defer k.mu.Unlock()
	if ran <= long || k.limit < k.maximum || s.collecting <= often*s.busy {
		return nil
	}
	return &Slow{Percent: int(100 * s.collecting / s.busy), Limit: k.limit}
}

// divide leaves the process its part of the maximum, and returns it.
func (k *keeper) divide(processes int) int64 {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.maximum = max(Limit, k.whole/int64(max(1, processes)))
	return k.maximum
}

var (
	// process is nil when golyze leaves the collector alone.
	process *keeper
	started time.Time

	noteMu sync.Mutex
	noted  *Slow // of a child process
	said   bool
	others string
)

// Start sets the limit of this process, and has it raised when needed. It reports
// whether it did: the settings of the user win.
func Start() bool {
	if os.Getenv("GOGC") != "" || os.Getenv("GOMEMLIMIT") != "" {
		return false
	}
	started = time.Now()
	debug.SetGCPercent(-1)
	debug.SetMemoryLimit(Limit)
	k := &keeper{limit: Limit, maximum: Limit}
	process = k
	given, err := strconv.ParseInt(os.Getenv(maximumEnv), 10, 64)
	if err == nil {
		k.maximum = max(Limit, given)
	} else {
		k.maximum = maximumOf(machine())
	}
	k.whole = k.maximum
	if k.maximum > Limit {
		afterEach(func() {
			if limit := k.collected(read()); limit > 0 {
				debug.SetMemoryLimit(limit)
			}
		})
	}
	return true
}

// afterEach calls f after each collection.
func afterEach(f func()) {
	type token struct{ _ [4]uintptr } // too large to share a block with others, which would keep it
	var again func(*token)
	again = func(t *token) {
		f()
		runtime.SetFinalizer(t, again)
	}
	runtime.SetFinalizer(&token{}, again)
}

// maximumOf is how far the limit goes, from the memory of the machine and the limit of
// the cgroup, 0 for none. Of a machine, others need memory too. What runs in a
// container is mostly the lint job.
func maximumOf(total, cgroup int64, known bool) int64 {
	switch {
	case !known || total <= 0:
		return Limit
	case cgroup > 0 && cgroup < total:
		return max(Limit, cgroup/4*3)
	}
	return max(Limit, total/2)
}

// Divide shares the maximum among processes that lint at the same time, this one
// included when it does.
func Divide(processes int) {
	if process != nil {
		part := process.divide(processes)
		noteMu.Lock()
		defer noteMu.Unlock()
		others = Maximum(part)
	}
}

// Others is the environment for the processes that Divide counted, if any.
func Others() []string {
	noteMu.Lock()
	defer noteMu.Unlock()
	if others == "" {
		return nil
	}
	return []string{others}
}

// Maximum is the environment for a process that golyze starts and that may go as far
// as n bytes.
func Maximum(n int64) string { return maximumEnv + "=" + strconv.FormatInt(n, 10) }

// Report returns what a process says to the one that started it: whether it, or one
// that it started, had too little memory.
func Report() *Slow {
	if process != nil {
		if s := process.slow(read(), time.Since(started)); s != nil {
			return s
		}
	}
	noteMu.Lock()
	defer noteMu.Unlock()
	return noted
}

// Note takes what Report returned in another process.
func Note(s *Slow) {
	if s == nil {
		return
	}
	noteMu.Lock()
	defer noteMu.Unlock()
	if noted == nil {
		noted = s
	}
}

// Said has Say write nothing, as another process does it.
func Said() {
	noteMu.Lock()
	defer noteMu.Unlock()
	said = true
}

// Say writes a line when the run had too little memory, once.
func Say(w io.Writer) {
	s := Report()
	noteMu.Lock()
	defer noteMu.Unlock()
	if s != nil && !said {
		said = true
		fmt.Fprintf(w, "golyze: %s\n", s)
	}
}
