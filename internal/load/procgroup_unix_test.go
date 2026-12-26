//go:build unix

package load

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// A command that is cancelled when it prints that it starts others, as an early
// go list is, leaves none of them.
func TestCancelledGroupLeavesNothing(t *testing.T) {
	const asCommand = "GOLYZE_TEST_STARTS_OTHERS"
	if os.Getenv(asCommand) != "" {
		fmt.Fprintln(os.Stderr, "sleep")
		for range 20 {
			_ = exec.Command("sleep", "30").Start()
		}
		time.Sleep(30 * time.Second)
		return
	}
	// A large process, as go is: a shell forks too fast to be killed meanwhile.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for i := range 60 {
		ctx, cancel := context.WithCancel(t.Context())
		cmd := exec.CommandContext(ctx, self, "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), asCommand+"=1")
		// The first process starts some time after the line.
		cmd.Stderr = &commandLog{onCommand: func() { time.Sleep(time.Duration(i) * 50 * time.Microsecond); cancel() }}
		err := runGroup(cmd)
		cancel()
		if err == nil {
			t.Fatal("the command was not cancelled")
		}
		group := -cmd.Process.Pid
		// What was killed is there until init has waited for it.
		for deadline := time.Now().Add(5 * time.Second); syscall.Kill(group, 0) == nil; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				_ = syscall.Kill(group, syscall.SIGKILL)
				t.Fatal("a process that the command started is left")
			}
		}
	}
}
