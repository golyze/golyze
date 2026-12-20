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
// runtime then allocates from the freed block, lowest addresses first, and
// keeps the mark when it returns pages to the kernel. It returns the
// block's address.
func hugePageHeap(n int) uintptr {
	b := make([]byte, n)
	_ = syscall.Madvise(b, syscall.MADV_HUGEPAGE)
	addr := uintptr(unsafe.Pointer(unsafe.SliceData(b)))
	runtime.KeepAlive(b)
	b = nil
	runtime.GC()
	return addr
}
