//go:build !linux

package golyzemain

func hugePageHeap(int) uintptr { return 0 }
