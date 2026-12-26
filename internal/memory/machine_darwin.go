package memory

import "golang.org/x/sys/unix"

func machine() (total, cgroup int64, known bool) {
	n, err := unix.SysctlUint64("hw.memsize")
	return int64(n), 0, err == nil
}
