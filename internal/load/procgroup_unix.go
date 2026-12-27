//go:build unix

package load

import (
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"
)

// killGroup makes cancelling cmd kill the processes it started too: go
// list -compiled runs the C compiler, which would keep running after the
// go command alone is killed.
func killGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		group := -cmd.Process.Pid
		err := syscall.Kill(group, syscall.SIGKILL)
		// Linux restarts a fork that a signal interrupts. Elsewhere a process that
		// is being started can join the group without getting the signal, and an
		// early go list is cancelled when it prints a command, which it then starts.
		if runtime.GOOS == "linux" {
			return err
		}
		// It fails once the group is empty or has only processes that ended.
		for range 1000 {
			if syscall.Kill(group, syscall.SIGKILL) != nil {
				break
			}
			time.Sleep(time.Millisecond)
		}
		return err
	}
}

func raise(s os.Signal) {
	if s, ok := s.(syscall.Signal); ok {
		_ = syscall.Kill(os.Getpid(), s)
	}
}
