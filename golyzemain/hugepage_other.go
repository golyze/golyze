//go:build !linux

package golyzemain

func hugePageHeap(int) (lo, hi uintptr) { return 0, 0 }
