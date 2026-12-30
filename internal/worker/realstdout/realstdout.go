// Package realstdout finds the standard output of a golyze with Go rules, whose
// file 1 is its standard error, before a rule can start a process.
//
// Of the packages whose imports are initialized, Go initializes the one with the
// first path next. This one imports only syscall, so it comes before os, and with
// that before every package that imports os/exec. A process that a rule's init
// leaves behind would otherwise hold the output open, and golyze run | cat would
// wait for its end.
package realstdout

import "syscall"

// Env has the number of the file.
const Env = "GOLYZE_STDOUT_FILE"

// File is the file that golyze prints to.
var File = 1

func init() {
	value, ok := syscall.Getenv(Env)
	if !ok {
		return
	}
	// A golyze that a rule starts has no such file.
	_ = syscall.Unsetenv(Env)
	fd := 0
	for _, c := range []byte(value) {
		if c < '0' || c > '9' || fd > 1<<20 {
			return
		}
		fd = 10*fd + int(c-'0')
	}
	if fd > 2 {
		syscall.CloseOnExec(fd)
		File = fd
	}
}
