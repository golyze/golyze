//go:build !linux && !darwin

package memory

func machine() (total, cgroup int64, known bool) { return 0, 0, false }
