//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package changed

import (
	"errors"
	"os"
	"syscall"
)

// lock waits for the lock on the file name. The lock lasts until unlock, or
// until every process that has the returned file open closes it or ends.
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

// unlock gives up the lock for every process that has the file open. Closing it
// is not enough: what a Go rule starts while its package is initialized inherits
// it, and can outlive golyze.
func unlock(f *os.File) {
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_ = f.Close()
}

// inherited is the lock that this process has from the one that started it.
var inherited *os.File

// KeepLock is called by the process that Command starts. It keeps the lock it
// inherited from the processes that it starts itself, which can outlive it.
// It returns the lock, if there is one, for a process that reads the tree too.
func KeepLock() []*os.File {
	syscall.CloseOnExec(3)
	var st syscall.Stat_t
	if syscall.Fstat(3, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFREG {
		return nil
	}
	// Not for the garbage collector, which closes files.
	inherited = os.NewFile(3, "lock")
	return []*os.File{inherited}
}
