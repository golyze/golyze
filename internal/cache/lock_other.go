//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd)

package cache

import (
	"errors"
	"os"
	"time"
)

func lock(string, bool, time.Duration) (*os.File, error) {
	return nil, errors.New("file locks are not supported on this system")
}
