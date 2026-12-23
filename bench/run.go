package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// Usage is what one child process cost. CPU and peak memory include the
// descendants it waited for, which covers `go list` and the compiler under
// golangci-lint.
type Usage struct {
	Wall   time.Duration
	User   time.Duration
	Sys    time.Duration
	MaxRSS int64 // bytes
	Exit   int
}

type command struct {
	dir     string
	env     []string
	args    []string
	stdout  io.Writer
	stderr  io.Writer
	timeout time.Duration
}

func (c command) run() (Usage, error) {
	ctx := context.Background()
	if c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, lookPath(c.args[0], c.env), c.args[1:]...)
	cmd.Dir = c.dir
	cmd.Env = c.env
	cmd.Stdout = c.stdout
	cmd.Stderr = c.stderr
	start := time.Now()
	err := cmd.Run()
	u := Usage{Wall: time.Since(start), Exit: -1}
	if ps := cmd.ProcessState; ps != nil {
		u.Exit = ps.ExitCode()
		u.User = ps.UserTime()
		u.Sys = ps.SystemTime()
		if ru, ok := ps.SysUsage().(*syscall.Rusage); ok {
			//golyze:ignore unconvert/unnecessary-conversion Maxrss is an int32 on 32-bit platforms
			u.MaxRSS = int64(ru.Maxrss)
			if runtime.GOOS == "linux" {
				u.MaxRSS *= 1024 // kilobytes on Linux, bytes on Darwin
			}
		}
	}
	if ctx.Err() == context.DeadlineExceeded {
		return u, fmt.Errorf("%s: timed out after %s", c.args[0], c.timeout)
	}
	if _, ok := errors.AsType[*exec.ExitError](err); ok {
		return u, nil // the caller decides what a non-zero exit means
	}
	return u, err
}

// lookPath resolves a bare command name against the child's PATH. exec.Command
// searches the parent's PATH, which would run the host's go instead of the
// toolchain the corpus pins.
func lookPath(name string, env []string) string {
	if strings.ContainsRune(name, filepath.Separator) {
		return name
	}
	for _, kv := range env {
		path, ok := strings.CutPrefix(kv, "PATH=")
		if !ok {
			continue
		}
		for _, dir := range filepath.SplitList(path) {
			p := filepath.Join(dir, name)
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
				return p
			}
		}
	}
	return name
}

// output runs a command that must succeed and returns its stdout.
func output(dir string, env []string, args ...string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	u, err := command{dir: dir, env: env, args: args, stdout: &stdout, stderr: &stderr}.run()
	if err == nil && u.Exit != 0 {
		err = fmt.Errorf("%s: exit %d: %s", strings.Join(args, " "), u.Exit, lastLines(stderr.String(), 8))
	}
	return stdout.Bytes(), err
}

func mustRun(dir string, env []string, args ...string) error {
	_, err := output(dir, env, args...)
	return err
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "%s "+format+"\n", append([]any{time.Now().Format("15:04:05")}, args...)...)
}
