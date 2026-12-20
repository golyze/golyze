package golyzemain

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestHugePageHeap checks that the block hugePageHeap freed is still
// marked for huge pages: a runtime that remapped freed heap memory would
// drop the mark, and the heap would take a page fault per 4KiB again.
func TestHugePageHeap(t *testing.T) {
	const n = 64 << 20
	addr := hugePageHeap(n)
	for _, a := range []uintptr{addr, addr + n - 1} {
		if flags := vmFlags(t, a); !strings.Contains(" "+flags+" ", " hg ") {
			t.Errorf("the mapping holding %#x has VmFlags %q, without hg (MADV_HUGEPAGE)", a, flags)
		}
	}
}

// vmFlags returns the VmFlags line of the mapping in /proc/self/smaps that
// holds addr.
func vmFlags(t *testing.T, addr uintptr) string {
	f, err := os.Open("/proc/self/smaps")
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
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
