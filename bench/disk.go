package main

import (
	"fmt"
	"os"
	"strconv"
	"syscall"
)

// checkFreeSpace stops before a repository when the disk holding the workdir
// is nearly full: clones, module downloads, and build caches all land there,
// and running out takes the whole machine down with the run.
func checkFreeSpace(w Workdir) error {
	minGB := 40
	if v, err := strconv.Atoi(os.Getenv("GOLYZE_BENCH_MIN_FREE_GB")); err == nil {
		minGB = v
	}
	if err := os.MkdirAll(string(w), 0o755); err != nil {
		return err
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(string(w), &st); err != nil {
		return err
	}
	freeGB := int(st.Bavail * uint64(st.Bsize) >> 30)
	if freeGB < minGB {
		return fmt.Errorf("only %d GB free under %s (need %d; GOLYZE_BENCH_MIN_FREE_GB changes it)", freeGB, w, minGB)
	}
	return nil
}
