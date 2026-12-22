//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package changed

import (
	"errors"
	"os"
	"syscall"
)

// lock waits for the lock on the file name. The lock lasts until every
// process that has the returned file open closes it or ends.
func lock(name string) (*os.File, error) {
	f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// KeepLock is called by the process that Command starts. It keeps the lock it
// inherited from the processes that it starts itself, which can outlive it.
func KeepLock() { syscall.CloseOnExec(3) }
