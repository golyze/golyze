//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd)

package changed

import "os"

func lock(string) (*os.File, error) { return nil, errNoLock }

func unlock(*os.File) {}

// KeepLock has nothing to keep: there are no locks here.
func KeepLock() []*os.File { return nil }
