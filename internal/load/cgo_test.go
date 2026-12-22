package load

import (
	"context"
	"testing"
	"time"
)

// TestCommandLog checks the signal that go list started building: no
// command when the build cache holds everything, the first command
// otherwise, and messages kept apart for errors.
func TestCommandLog(t *testing.T) {
	for _, tc := range []struct {
		name, out string
		called    bool
		messages  string
	}{
		{"cached", "WORK=/tmp/go-build1\n", false, ""},
		{"building", "WORK=/tmp/go-build1\nmkdir -p $WORK/b001/\ncd /src/x\n", true, ""},
		{"comment", "WORK=/tmp/go-build1\n# example.com/x\n", true, ""},
		{"message", "WORK=/tmp/go-build1\ngo: warning: something\n", false, "go: warning: something\n"},
	} {
		calls := 0
		l := &commandLog{onCommand: func() { calls++ }}
		// Written in two pieces, as a pipe may split a line.
		half := len(tc.out) / 2
		_, _ = l.Write([]byte(tc.out[:half]))
		_, _ = l.Write([]byte(tc.out[half:]))
		if (calls > 0) != tc.called || calls > 1 {
			t.Errorf("%s: onCommand called %d times", tc.name, calls)
		}
		if got := l.messages.String(); got != tc.messages {
			t.Errorf("%s: messages %q, want %q", tc.name, got, tc.messages)
		}
	}
}

func TestLimiter(t *testing.T) {
	l := newLimiter(1)
	ctx := context.Background()
	if !l.acquire(ctx) {
		t.Fatal("first acquire failed")
	}
	got := make(chan bool)
	go func() { got <- l.acquire(ctx) }()
	select {
	case <-got:
		t.Fatal("second acquire passed the limit of one")
	case <-time.After(20 * time.Millisecond):
	}
	l.set(2)
	if !<-got {
		t.Fatal("raising the limit did not let the second acquire through")
	}
	cctx, cancel := context.WithCancel(ctx)
	go func() { got <- l.acquire(cctx) }()
	cancel()
	if <-got {
		t.Error("acquire succeeded after its context was cancelled")
	}
}
