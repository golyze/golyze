package golyzemain

import (
	"runtime"
	"syscall"
	"unsafe"
)

// hugePageHeap has the runtime map n bytes of heap and marks them for
// transparent huge pages before anything is stored there. Where the kernel
// gives huge pages only to memory that asks for them (the "madvise" mode
// common on Linux distributions), the heap otherwise takes a page fault for
// every 4KiB it first touches, and a run that grows its heap to gigabytes
// spent a sixth of its CPU time in the kernel on the Linux runners. The
// runtime then allocates from the freed blocks, lowest addresses first,
// and keeps the mark when it returns pages to the kernel.
//
// The blocks are small: the runtime zeroes a whole span when any of its
// pages was used before, and one block of n bytes that began in such pages
// was zeroed, and so brought into memory, whole (3GiB, 1.5s of system time,
// in one run of twenty). It returns the address range the blocks span.
func hugePageHeap(n int) (lo, hi uintptr) {
	const block = 4 << 20
	blocks := make([][]byte, 0, n/block)
	lo = ^uintptr(0)
	for range n / block {
		b := make([]byte, block)
		p := uintptr(unsafe.Pointer(unsafe.SliceData(b)))
		lo, hi = min(lo, p), max(hi, p+block)
		blocks = append(blocks, b)
	}
	// One call for the whole range: a gap the runtime has not mapped makes
	// it fail with ENOMEM, but the mappings around it are marked.
	syscall.Syscall(syscall.SYS_MADVISE, lo, hi-lo, syscall.MADV_HUGEPAGE)
	runtime.KeepAlive(blocks)
	blocks = nil
	runtime.GC()
	return lo, hi
}
