//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd)

package changed

import "os"

func lock(string) (*os.File, error) { return nil, errNoLock }

// KeepLock has nothing to keep: there are no locks here.
func KeepLock() {}
