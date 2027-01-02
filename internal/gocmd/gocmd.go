// Package gocmd runs the go command.
package gocmd

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/golyze/golyze/internal/tempdir"
)

// In is where the go command runs. Without Env it has the environment of this process.
type In struct {
	Dir string
	Env []string
}

// Error is a go command that failed.
type Error struct {
	Command string // such as go list
	Err     error
	Stderr  string
}

func (e *Error) Error() string {
	text := e.Command + ": " + e.Err.Error()
	if e.Stderr != "" {
		text += ": " + e.Stderr
	}
	return text
}

func (e *Error) Unwrap() error { return e.Err }

// Output returns what go prints with args. Its error is an *Error.
func (in In) Output(ctx context.Context, args ...string) ([]byte, error) {
	r, err := in.Run(ctx, args...)
	return r.Stdout, err
}

// Result is what a go command did, also of one that failed.
type Result struct {
	Stdout []byte
	Stderr string
	CPU    time.Duration // of go and what it waited for
}

// RunClean is Run for a command that builds. It leaves none of the temporary files of go
// and the compilers, also when a signal ends golyze.
func (in In) RunClean(args ...string) (Result, error) {
	if in.Env == nil {
		in.Env = os.Environ()
	}
	parent, err := TempParent(in.Dir, in.Env)
	if err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan struct{})
	// go would make the directory again.
	dir, remove, err := tempdir.MakeFor(parent, "golyze-go-", func() { cancel(); <-ended })
	if err != nil {
		return Result{}, err
	}
	defer remove()
	defer close(ended)
	in.Env = append(slices.Clip(in.Env), "TMPDIR="+dir, "GOTMPDIR="+dir)
	return in.Run(ctx, args...)
}

// Run runs go with args. Its error is an *Error.
func (in In) Run(ctx context.Context, args ...string) (Result, error) {
	cmd := exec.CommandContext(ctx, "go", args...) //golyze:ignore local/gocommand this is the package for it
	cmd.Dir, cmd.Env = in.Dir, in.Env
	// Killed, go would leave its temporary files and the commands that it runs.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	r := Result{Stdout: stdout.Bytes(), Stderr: strings.TrimSpace(stderr.String())}
	if cmd.ProcessState != nil {
		r.CPU = cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()
	}
	if err != nil {
		if ctx.Err() != nil {
			// Not that it was killed.
			err = context.Cause(ctx)
		}
		err = &Error{Command: "go " + args[0], Err: err, Stderr: r.Stderr}
	}
	return r, err
}
