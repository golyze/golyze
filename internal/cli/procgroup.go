package cli

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/golyze/golyze/internal/load"
)

// ownGroup has cmd, another golyze, lead a process group, which holds the
// commands that it starts.
//
// When cmd is cancelled, it ends what it started. A process that only gets
// SIGKILL leaves the commands with a group of their own.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
}

// endGroup kills what is left of the group of cmd, which has ended.
func endGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

// stopSignal returns the channel that gets the signal of ownGroup's Cancel. The
// process then also survives what it prints when nobody reads it any more,
// which would otherwise end it before it has ended what it started.
func stopSignal() <-chan os.Signal {
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	stopped := make(chan os.Signal, 1)
	signal.Notify(stopped, syscall.SIGTERM)
	return stopped
}

// golyzeGroup are the golyzes with ownGroup that a process runs.
type golyzeGroup struct {
	ended   context.Context
	cancel  context.CancelFunc
	running sync.RWMutex
}

func newGolyzeGroup() *golyzeGroup {
	g := &golyzeGroup{}
	g.ended, g.cancel = context.WithCancel(context.Background())
	return g
}

// enter returns the context for one of them, and what to call after its end.
func (g *golyzeGroup) enter(ctx context.Context) (context.Context, func()) {
	g.running.RLock()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(g.ended, cancel)
	return ctx, func() { stop(); cancel(); g.running.RUnlock() }
}

// end ends them, waits until they are gone, and lets no other start.
func (g *golyzeGroup) end() {
	g.cancel()
	g.running.Lock()
}

// endCommands ends the commands of this process, which has ownGroup and
// catches SIGTERM.
func endCommands() {
	load.KillCommands()
	if syscall.Getpgrp() == os.Getpid() {
		_ = syscall.Kill(0, syscall.SIGTERM)
	}
}

// removeTemp removes a directory in which commands that were just ended can
// still make a file, for which os.RemoveAll fails.
func removeTemp(dir string) {
	for range 100 {
		if os.RemoveAll(dir) == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// endSelf ends this process, and with ownGroup every one that it started. The
// golyzes among them that lead a group too end theirs when this one is gone.
func endSelf() {
	load.KillCommands()
	if syscall.Getpgrp() == os.Getpid() {
		_ = syscall.Kill(0, syscall.SIGKILL)
	}
	os.Exit(2)
}
