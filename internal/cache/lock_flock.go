//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package cache

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// lock takes the lock on the file name, which other processes can share unless
// one holds it exclusively. It lasts until every process that has the returned
// file open closes it or ends. The error is errBusy when another process still
// has the lock after wait: a stopped process must not stop the others.
func lock(name string, exclusive bool, wait time.Duration) (*os.File, error) {
	flag, how := os.O_RDONLY, syscall.LOCK_SH
	if exclusive {
		flag, how = os.O_RDWR, syscall.LOCK_EX // NFS wants a writable file
	}
	// The open of a pipe would wait for as long as nobody writes to it.
	f, err := os.OpenFile(name, flag|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o644)
	if err != nil {
		return nil, err
	}
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, errors.Join(err, errors.New("the lock is not a file"))
	}
	for start := time.Now(); ; time.Sleep(time.Millisecond) {
		err = syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		busy := errors.Is(err, syscall.EWOULDBLOCK)
		if busy && time.Since(start) >= wait {
			err = errBusy
		} else if busy || errors.Is(err, syscall.EINTR) {
			continue
		}
		_ = f.Close()
		return nil, err
	}
}
