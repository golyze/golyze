//go:build unix

package tempdir

import (
	"os"
	"syscall"
)

// Raise sends a signal to this process, which nothing handles any more.
func Raise(s os.Signal) {
	if s, ok := s.(syscall.Signal); ok {
		_ = syscall.Kill(os.Getpid(), s)
	}
}
