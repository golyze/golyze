package load

import (
	"errors"
	"os/exec"
	"sync"
)

// grouped are the commands that run in a process group of their own.
var grouped struct {
	sync.Mutex
	running map[*exec.Cmd]bool
	ended   bool
}

// runGroup runs cmd in a process group of its own, so that cancelling it kills
// the processes that it started too.
func runGroup(cmd *exec.Cmd) error {
	killGroup(cmd)
	if err := startGroup(cmd); err != nil {
		return err
	}
	err := cmd.Wait()
	grouped.Lock()
	defer grouped.Unlock()
	delete(grouped.running, cmd)
	return err
}

func startGroup(cmd *exec.Cmd) error {
	grouped.Lock()
	defer grouped.Unlock()
	if grouped.ended {
		return errors.New("golyze is ending")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if grouped.running == nil {
		grouped.running = map[*exec.Cmd]bool{}
	}
	grouped.running[cmd] = true
	return nil
}

// KillCommands kills the commands that have a process group of their own, and
// starts no other. It is for a process that is about to end with its own group,
// which does not reach them.
func KillCommands() {
	grouped.Lock()
	defer grouped.Unlock()
	grouped.ended = true
	for cmd := range grouped.running {
		_ = cmd.Cancel()
	}
}
