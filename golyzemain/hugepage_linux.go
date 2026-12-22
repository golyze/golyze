package golyzemain

import (
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

// hugePageHeap has the runtime map n bytes of heap and marks them for
// transparent huge pages before anything is stored there. Where the kernel
// gives huge pages only to memory that asks for them (the "madvise" mode
// common on Linux distributions), the heap otherwise takes a page fault for
// every 4KiB it first touches, and a run that grows its heap to gigabytes
// spent a sixth of its CPU time in the kernel on the Linux runners. The
// runtime then allocates from the freed block, lowest addresses first, and
// keeps the mark when it returns pages to the kernel. It returns the
// block's address range.
//
// strings.Builder.Grow allocates without zeroing: a []byte block was zeroed
// whole when it began in pages used before, which brought all n bytes into
// memory (3GiB, 1.5s of system time, in one run of twenty), and blocks
// small enough to keep that cheap cost 3 to 12% on short runs.
func hugePageHeap(n int) (lo, hi uintptr) {
	var b strings.Builder
	b.Grow(n)
	b.WriteByte(0)
	lo = uintptr(unsafe.Pointer(unsafe.StringData(b.String())))
	// A kernel that refuses the advice only leaves the pages small.
	_, _, _ = syscall.Syscall(syscall.SYS_MADVISE, lo, uintptr(n), syscall.MADV_HUGEPAGE)
	runtime.KeepAlive(&b)
	b = strings.Builder{}
	runtime.GC()
	return lo, lo + uintptr(n)
}
