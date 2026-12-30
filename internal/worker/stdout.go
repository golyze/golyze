package worker

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/golyze/golyze/internal/worker/realstdout"
)

// output is the standard output that a golyze with Go rules was started with. Its
// file 1 is its standard error from the start: a rule can print as early as its
// package's initialization, before any code of golyze runs, also through a
// process that it starts, and would break the report.
type output struct{ file *os.File }

// Stdout returns what golyze prints to: the standard output that Exec or GiveStdout
// kept from the Go rules, or given in a process that neither of them started.
func Stdout(given io.Writer) io.Writer {
	if realstdout.File == 1 {
		return given
	}
	return &output{os.NewFile(uintptr(realstdout.File), "/dev/stdout")}
}

// Write ends the process when nobody reads the output any more, as with
// golyze run | head. Go does so by itself only for the files 1 and 2.
func (o *output) Write(b []byte) (int, error) {
	n, err := o.file.Write(b)
	if errors.Is(err, syscall.EPIPE) && unix.Dup2(realstdout.File, 1) == nil {
		_, err = first.Write(b[n:])
	}
	return n, err
}

// first is not os.Stdout, which a rule can replace.
var first = os.NewFile(1, "/dev/stdout")

// GiveStdout has cmd, a golyze that can have the Go rules of this one, print to
// stdout. Its standard error has to be set.
func GiveStdout(cmd *exec.Cmd, stdout io.Writer) {
	o, ok := stdout.(*output)
	if !ok {
		cmd.Stdout = stdout
		return
	}
	cmd.Stdout = cmd.Stderr
	cmd.ExtraFiles = append(cmd.ExtraFiles, o.file)
	cmd.Env = append(cmd.Environ(), realstdout.Env+"="+strconv.Itoa(2+len(cmd.ExtraFiles)))
}
