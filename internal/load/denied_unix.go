//go:build unix

package load

import (
	"errors"

	"golang.org/x/sys/unix"
)

// denied reports whether this process has no permission to read the file. It does not
// open it, which might not end for a pipe.
func denied(path string) bool {
	return errors.Is(unix.Faccessat(unix.AT_FDCWD, path, unix.R_OK, unix.AT_EACCESS), unix.EACCES)
}
