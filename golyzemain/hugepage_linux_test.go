package golyzemain

import (
	"bufio"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// TestHugePageHeap checks that the block hugePageHeap freed is still
// marked for huge pages: a runtime that remapped freed heap memory would
// drop the mark, and the heap would take a page fault per 4KiB again.
func TestHugePageHeap(t *testing.T) {
	const n = 256 << 20
	// Memory used and freed before, which the runtime zeroes when it
	// allocates it again.
	for range 64 {
		sink = append(sink, make([]byte, 1<<20))
	}
	sink = nil
	runtime.GC()
	before := rss(t)
	lo, hi := hugePageHeap(n)
	if hi-lo < n {
		t.Fatalf("hugePageHeap(%d) spans %d bytes", n, hi-lo)
	}
	for _, a := range []uintptr{lo, lo + (hi-lo)/2, hi - 1} {
		if flags := vmFlags(t, a); !strings.Contains(" "+flags+" ", " hg ") {
			t.Errorf("the mapping holding %#x has VmFlags %q, without hg (MADV_HUGEPAGE)", a, flags)
		}
	}
	if grown := rss(t) - before; grown > n/4 {
		t.Errorf("hugePageHeap(%d) brought %d bytes into memory", n, grown)
	}
}

var sink [][]byte

// rss returns the process's resident set size in bytes.
func rss(t *testing.T) int {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Skip(err)
	}
	for line := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(line, "VmRSS:"); ok {
			kb, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(v), " kB"))
			if err != nil {
				t.Fatal(err)
			}
			return kb << 10
		}
	}
	t.Fatal("no VmRSS in /proc/self/status")
	return 0
}

// vmFlags returns the VmFlags line of the mapping in /proc/self/smaps that
// holds addr.
func vmFlags(t *testing.T, addr uintptr) string {
	f, err := os.Open("/proc/self/smaps")
	if err != nil {
		t.Skip(err)
	}
	defer func() { _ = f.Close() }()
	in := false
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := s.Text()
		if lo, hi, ok := mapping(line); ok {
			in = lo <= uint64(addr) && uint64(addr) < hi
			continue
		}
		if in && strings.HasPrefix(line, "VmFlags:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "VmFlags:"))
		}
	}
	t.Fatalf("no mapping in /proc/self/smaps holds %#x", addr)
	return ""
}

// mapping parses the address range of a mapping's first line in smaps,
// such as "c000000000-c004000000 rw-p 00000000 00:00 0".
func mapping(line string) (lo, hi uint64, ok bool) {
	r, _, found := strings.Cut(line, " ")
	if !found {
		return 0, 0, false
	}
	l, h, found := strings.Cut(r, "-")
	if !found {
		return 0, 0, false
	}
	lo, err1 := strconv.ParseUint(l, 16, 64)
	hi, err2 := strconv.ParseUint(h, 16, 64)
	return lo, hi, err1 == nil && err2 == nil
}
