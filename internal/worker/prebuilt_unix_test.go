//go:build unix

package worker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestSlowFile has files that golyze must not wait for, as on a network share that does
// not answer. A named pipe stands for it: a system call waits there until someone writes.
func TestSlowFile(t *testing.T) {
	const want = "took too long"
	for _, tt := range []struct {
		name string
		// write has the other end of the pipe. Without it, nobody opens the pipe.
		write func(*os.File)
	}{
		{"does not open", nil},
		{"stops in the middle", func(w *os.File) { _, _ = w.WriteString("PK") }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pipe := filepath.Join(t.TempDir(), "pipe")
			if err := syscall.Mkfifo(pipe, 0o644); err != nil {
				t.Skip(err)
			}
			// It does not wait for a reader, and lets the one left behind go on.
			open := func() {
				w, err := os.OpenFile(pipe, os.O_RDWR, 0)
				if err != nil {
					t.Error(err)
					return
				}
				t.Cleanup(func() { _ = w.Close() })
				if tt.write != nil {
					tt.write(w)
				}
			}
			if tt.write != nil {
				open()
			} else {
				t.Cleanup(open)
			}
			ctx, cancel := context.WithTimeoutCause(t.Context(), 200*time.Millisecond, errors.New(want))
			defer cancel()
			failed := make(chan error, 1)
			go func() {
				failed <- fetch(ctx, "file://"+pipe, filepath.Join(t.TempDir(), "archive"), strings.Repeat("0", 64), unasked)
			}()
			select {
			case err := <-failed:
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("got %v, want %q", err, want)
				}
			case <-time.After(10 * time.Second):
				t.Error("still waiting after 10s")
			}
		})
	}
}
