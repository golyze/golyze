package config

import (
	"io/fs"
	"syscall"
	"testing"
)

// Were a failed disk an absence, a run that looks for .golyze.yaml there would go on
// without the configuration, and pass.
func TestAbsent(t *testing.T) {
	for err, want := range map[error]bool{
		nil:               false,
		syscall.ENOENT:    true,
		syscall.ENOTDIR:   true,
		syscall.EACCES:    true,
		syscall.EIO:       false,
		syscall.ESTALE:    false,
		syscall.ETIMEDOUT: false,
	} {
		if err != nil {
			err = &fs.PathError{Op: "lstat", Path: FileName, Err: err}
		}
		if got := absent(err); got != want {
			t.Errorf("absent(%v) = %v, want %v", err, got, want)
		}
	}
}
