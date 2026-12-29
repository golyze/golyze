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
		v2 = "30 23 0:26 / /sys/fs/cgroup rw - cgroup2 cgroup2 rw\n"
		v1 = "45 41 0:33 / /sys/fs/cgroup/memory rw - cgroup cgroup rw,memory\n44 41 0:32 / /sys/fs/cgroup/cpuset rw - cgroup cgroup rw,cpuset\n"
	)
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  int64
	}{
		{"a machine", map[string]string{"proc/self/cgroup": "0::/user.slice\n", "proc/self/mountinfo": v2, "sys/fs/cgroup/user.slice/memory.max": "max\n"}, 16},
		{"the root cgroup", map[string]string{"proc/self/cgroup": "0::/\n", "proc/self/mountinfo": v2, "sys/fs/cgroup/cgroup.procs": ""}, 16},
		{"a container", map[string]string{"proc/self/cgroup": "0::/\n", "proc/self/mountinfo": v2, "sys/fs/cgroup/memory.max": "8589934592\n"}, 6},
		{"a limit further up", map[string]string{"proc/self/cgroup": "0::/a/b\n", "proc/self/mountinfo": v2, "sys/fs/cgroup/a/memory.max": "8589934592\n", "sys/fs/cgroup/a/b/memory.max": "17179869184\n"}, 6},
		{"a small container", map[string]string{"proc/self/cgroup": "0::/\n", "proc/self/mountinfo": v2, "sys/fs/cgroup/memory.max": "4294967296\n"}, 3},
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
		if got := maximumOf(linuxMemory(root)); got != tc.want*gib {
			t.Errorf("%s: %d bytes, want %d GiB", tc.name, got, tc.want)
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
	if got := k.divide(2); got != 4*gib {
		t.Errorf("a half of 8 GiB is %d", got)
	}
	if got := k.divide(3); got != Limit {
		t.Errorf("less than 3 GiB: %d", got)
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
