package memory

import (
	"runtime"
	"testing"
	"testing/fstest"
	"time"
)

const gib = 1 << 30

func TestLinuxMemory(t *testing.T) {
	const (
		v2 = "23 1 259:1 / / rw - ext4 /dev/root rw\n30 23 0:26 / /sys/fs/cgroup rw - cgroup2 cgroup2 rw\n"
		v1 = "44 41 0:32 / /sys/fs/cgroup/cpuset rw - cgroup cgroup rw,cpuset\n45 41 0:33 / /sys/fs/cgroup/memory rw - cgroup cgroup rw,memory\n"
	)
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  float64 // GiB
	}{
		{"a machine", map[string]string{"proc/self/cgroup": "0::/user.slice\n", "proc/self/mountinfo": v2, "sys/fs/cgroup/user.slice/memory.max": "max\n"}, 16},
		{"the root cgroup", map[string]string{"proc/self/cgroup": "0::/\n", "proc/self/mountinfo": v2, "sys/fs/cgroup/cgroup.procs": ""}, 16},
		{"a container", map[string]string{"proc/self/cgroup": "0::/\n", "proc/self/mountinfo": v2, "sys/fs/cgroup/memory.max": "8589934592\n"}, 6},
		{"a limit further up", map[string]string{"proc/self/cgroup": "0::/a/b\n", "proc/self/mountinfo": v2, "sys/fs/cgroup/a/memory.max": "8589934592\n", "sys/fs/cgroup/a/b/memory.max": "17179869184\n"}, 6},
		{"a limit of its own", map[string]string{"proc/self/cgroup": "0::/a/b\n", "proc/self/mountinfo": v2, "sys/fs/cgroup/a/memory.max": "max\n", "sys/fs/cgroup/a/b/memory.max": "8589934592\n"}, 6},
		{"a small container", map[string]string{"proc/self/cgroup": "0::/\n", "proc/self/mountinfo": v2, "sys/fs/cgroup/memory.max": "4294967296\n"}, 3},
		{"a tiny container", map[string]string{"proc/self/cgroup": "0::/\n", "proc/self/mountinfo": v2, "sys/fs/cgroup/memory.max": "1073741824\n"}, 0.75},
		{"more than the machine", map[string]string{"proc/self/cgroup": "0::/\n", "proc/self/mountinfo": v2, "sys/fs/cgroup/memory.max": "99999999999999\n"}, 16},
		{"version 1", map[string]string{"proc/self/cgroup": "4:memory:/x\n0::/\n", "proc/self/mountinfo": v1, "sys/fs/cgroup/memory/x/memory.limit_in_bytes": "8589934592\n", "sys/fs/cgroup/memory/memory.limit_in_bytes": "9223372036854771712\n"}, 6},
		{"version 1, by its path outside", map[string]string{"proc/self/cgroup": "4:memory:/docker/x\n", "proc/self/mountinfo": "45 41 0:33 /docker/x /sys/fs/cgroup/memory rw - cgroup cgroup rw,memory\n", "sys/fs/cgroup/memory/memory.limit_in_bytes": "8589934592\n"}, 6},
		{"no cgroup file", map[string]string{"proc/self/mountinfo": v2}, 3},
		{"no mount", map[string]string{"proc/self/cgroup": "0::/\n", "proc/self/mountinfo": ""}, 3},
	} {
		root := fstest.MapFS{"proc/meminfo": {Data: []byte("MemTotal:       33554432 kB\nMemFree: 1 kB\n")}}
		for name, data := range tc.files {
			root[name] = &fstest.MapFile{Data: []byte(data)}
		}
		if got := maximumOf(linuxMemory(root)); float64(got) != tc.want*gib {
			t.Errorf("%s: %d bytes, want %g GiB", tc.name, got, tc.want)
		}
	}
	if got := maximumOf(linuxMemory(fstest.MapFS{})); got != Limit {
		t.Errorf("without /proc: %d", got)
	}
}

func TestLimitIsRaised(t *testing.T) {
	k := &keeper{limit: Limit, maximum: 8 * gib, whole: 8 * gib}
	step := func(busy, share float64, live, want int64) {
		t.Helper()
		k.collected(sample{k.last.busy + busy, k.last.collecting + share*busy, live})
		if k.limit != want {
			t.Fatalf("the limit is %d, want %d", k.limit, want)
		}
	}
	step(1, 0.5, 2*gib, 3*gib) // the first
	step(1, 0.1, 2*gib, 3*gib) // not in a row
	step(1, 0.5, 2*gib, 3*gib) //
	step(1, 0.5, 1*gib, 3*gib) // little is live
	step(1, 0.5, 2*gib, 5*gib) // the third in a row
	step(1, 0.5, 3*gib, 5*gib) // again from here
	step(1, 0.5, 3*gib, 5*gib*3/2)
	step(1, 0.5, 6*gib, 5*gib*3/2)
	step(1, 0.5, 6*gib, 8*gib) // the maximum
	if s := k.slow(sample{10, 5.4, 0}, 6*time.Second); s == nil || s.String() != "slow: 54% of the CPU time went into freeing memory, because the run needs more than the 8 GiB it may use; GOGC=off with GOMEMLIMIT=<n>GiB gives it more" {
		t.Errorf("slow: %v", s)
	}
	for what, s := range map[string]*Slow{
		"a short run":    k.slow(sample{10, 5, 0}, 5*time.Second),
		"little of it":   k.slow(sample{10, 3, 0}, time.Minute),
		"not at maximum": (&keeper{limit: Limit, maximum: 4 * gib}).slow(sample{10, 5, 0}, time.Minute),
	} {
		if s != nil {
			t.Errorf("%s: %s", what, s)
		}
	}
	if (&keeper{limit: Limit, maximum: Limit}).slow(sample{10, 5, 0}, time.Minute) == nil {
		t.Error("nothing is said of a run that has 3 GiB at most")
	}
	if s := (&keeper{limit: gib, maximum: gib}).slow(sample{10, 5, 0}, time.Minute); s == nil || s.String() != "slow: 50% of the CPU time went into freeing memory, because the run needs more than the 1 GiB it may use; a container with a higher memory limit gives it more" {
		t.Errorf("in a small container: %v", s)
	}
}

func TestSharedMaximum(t *testing.T) {
	const tenth = gib / 10
	for _, tc := range []struct {
		name                string
		least, limit, whole int64
		half, third         int64 // of divide
		// garbage: lend gives it back, which leaves 0.8 GiB.
		garbage          bool
		keeps, lends     int64
		limitOfTwoThirds int64
	}{
		{"a machine", Limit, 3 * gib, 8 * gib, 4 * gib, 3 * gib, false, 3 * gib, 5 * gib, 3 * gib},
		{"a small machine", Limit, 3 * gib, 4 * gib, 3 * gib, 3 * gib, true, gib, 3 * gib, 3 * gib},
		{"a machine, with a raised limit", Limit, 8 * gib, 8 * gib, 4 * gib, 3 * gib, true, gib, 7 * gib, 3 * gib},
		{"a container", 0, 3 * gib, 6 * gib, 3 * gib, 2 * gib, false, 3 * gib, 3 * gib, 2 * gib},
		{"a small container", 0, 3 * gib, 3 * gib, 3 * gib / 2, gib, true, gib, 2 * gib, gib},
		{"a container with less than is left", 0, gib, gib, gib / 2, gib / 3, true, gib, gib / 2, gib / 3},
	} {
		newKeeper := func() *keeper {
			return &keeper{least: tc.least, limit: tc.limit, maximum: tc.whole, whole: tc.whole}
		}
		k, freed := newKeeper(), false
		lent, ended := k.lend(func() int64 { freed = true; return 8 * tenth })
		// 0.8 GiB and a quarter of it.
		if near := func(a, b int64) bool { return max(a, b)-min(a, b) < 16 }; freed != tc.garbage || !near(k.limit, tc.keeps) || k.maximum != k.limit || !near(lent, tc.lends) {
			t.Errorf("%s: garbage given back %t, keeps %d, lends %d", tc.name, freed, k.limit, lent)
		}
		ended()
		if k.limit != tc.limit || k.maximum != tc.whole {
			t.Errorf("%s: %d and %d after it", tc.name, k.limit, k.maximum)
		}
		if got := k.divide(2); got != tc.half {
			t.Errorf("%s: a half is %d", tc.name, got)
		}
		if got := k.divide(3); got != tc.third || k.limit != tc.limitOfTwoThirds {
			t.Errorf("%s: a third is %d, with the limit %d", tc.name, got, k.limit)
		}
	}
	k := &keeper{limit: 3 * gib, maximum: 3 * gib, whole: 3 * gib}
	if k.lend(func() int64 { return 1 << 20 }); k.limit != 1<<20+spare {
		t.Errorf("a process that holds little keeps %d", k.limit)
	}
}

func TestAfterEach(t *testing.T) {
	calls := make(chan bool, 1)
	afterEach(func() {
		select {
		case calls <- true:
		default: // waiting would hold up every finalizer of the process
		}
	})
	timeout := time.After(10 * time.Second)
	for called := 0; called < 3; {
		// One collection is not enough: afterEach misses one that runs before
		// it is set up again.
		runtime.GC()
		select {
		case <-calls:
			called++
		case <-time.After(10 * time.Millisecond):
		case <-timeout:
			t.Fatalf("called %d times, want 3", called)
		}
	}
}
