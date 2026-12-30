package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/memory"
)

// leftPipe reads what a process has written to a pipe. Once the process has
// ended, no read waits long for more: another can hold the pipe open.
type leftPipe struct {
	*os.File
	ended atomic.Bool
}

func (p *leftPipe) limit() { _ = p.SetReadDeadline(time.Now().Add(2 * time.Second)) }

func (p *leftPipe) end() {
	p.ended.Store(true)
	p.limit() // for a read that waits now
}

// Read starts the time anew, since the reader can have been busy for longer.
func (p *leftPipe) Read(b []byte) (int, error) {
	if p.ended.Load() {
		p.limit()
	}
	return p.File.Read(b)
}

// readFindings runs a golyze internal-findings.
func readFindings(cmd *exec.Cmd, input any, log io.Writer, warn func(string)) (*findings, error) {
	return readResult[findings](cmd, input, log, warn)
}

// readResult runs a hidden golyze command and returns what it writes to -out. What
// it prints goes to log, or without one into the error when it fails.
//
// A process that a Go rule started can outlive it with what it inherited: the
// pipe of the findings, as long as the rule's package is being initialized, and
// the standard error. So nothing here waits for the end of either.
func readResult[T any, R interface {
	*T
	warning() string
	slow() *memory.Slow
}](cmd *exec.Cmd, input any, log io.Writer, warn func(string)) (*T, error) {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if log != nil {
		cmd.Stderr = log
	}
	// The findings do not come by the standard output, to which a Go rule can
	// print as early as its package's initialization.
	cmd.Stdout = cmd.Stderr
	cmd.WaitDelay = time.Second
	if os.Getenv("GOLYZE_CACHE") != "" {
		// The command can run elsewhere, where a relative path leads elsewhere.
		cmd.Env = append(cmd.Environ(), "GOLYZE_CACHE="+cache.DefaultDir())
	}
	r, out, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	in := &leftPipe{File: r}
	defer func() { _ = in.Close() }()
	defer func() { _ = out.Close() }()
	// This one ends when this process does, however that ends. It is not the
	// standard input, for whose end a rule would wait.
	places, alive, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer func() { _ = places.Close() }()
	defer func() { _ = alive.Close() }()
	cmd.ExtraFiles = append(slices.Clone(cmd.ExtraFiles), places, out)
	fd := 2 + len(cmd.ExtraFiles)
	cmd.Args = slices.Insert(cmd.Args, 2, "-in", strconv.Itoa(fd-1), "-out", strconv.Itoa(fd))
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	_, _ = places.Close(), out.Close()
	ended := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		in.end()
		// What it left can hold the other end, and never read.
		_ = alive.Close()
		ended <- err
	}()
	// When it is gone, what it printed says why.
	_ = json.NewEncoder(alive).Encode(input)
	res := R(new(T))
	lines := json.NewDecoder(in)
	for err = lines.Decode(res); err == nil && res.warning() != ""; err = lines.Decode(res) {
		warn(res.warning())
		res = new(T)
	}
	if err == nil {
		memory.Note(res.slow())
		// The line's end, without which it could not finish writing.
		_, _ = io.ReadFull(io.MultiReader(lines.Buffered(), in), make([]byte, 1))
	}
	_ = in.Close()
	exit := <-ended
	if errors.Is(exit, exec.ErrWaitDelay) {
		exit = nil // it ended well
	}
	if exit == nil && err != nil {
		exit = fmt.Errorf("it ended without a result: %w", err)
	}
	if exit != nil {
		if stderr.Len() > 0 {
			exit = fmt.Errorf("%w: %s", exit, stderr.String())
		}
		return nil, exit
	}
	return res, nil
}

// pipes opens what readResult hands to a process.
func pipes(in, out int) (*os.File, *os.File) {
	syscall.CloseOnExec(out)
	return inputPipe(in), os.NewFile(uintptr(out), "result")
}

// inputPipe opens the pipe that another golyze writes to. The processes that
// this one starts must not keep it.
func inputPipe(fd int) *os.File {
	syscall.CloseOnExec(fd)
	return os.NewFile(uintptr(fd), "input")
}

func (f *findings) warning() string { return f.Warning }

func (f *findings) slow() *memory.Slow { return f.Slow }
