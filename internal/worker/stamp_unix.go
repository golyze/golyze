//go:build linux || darwin

package worker

import (
	"errors"
	"io/fs"

	"golang.org/x/sys/unix"
)

// stampOf is that of path itself, also when it is a symbolic link, and the zero value
// when nothing is there.
func stampOf(path string) (stamp, error) {
	var st unix.Stat_t
	switch err := unix.Lstat(path, &st); {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, unix.ENOTDIR):
		return stamp{}, nil
	case err != nil:
		return stamp{}, &fs.PathError{Op: "lstat", Path: path, Err: err}
	}
	return stamp{
		dev: uint64(st.Dev), ino: st.Ino, size: st.Size,
		modified: st.Mtim.Nano(), change: st.Ctim.Nano(),
		link: st.Mode&unix.S_IFMT == unix.S_IFLNK,
	}, nil
}
