//go:build unix

package load

import (
	"os/exec"
	"syscall"
)

// killGroup makes cancelling cmd kill the processes it started too: go
// list -compiled runs the C compiler, which would keep running after the
// go command alone is killed.
func killGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
