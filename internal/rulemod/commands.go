package rulemod

import (
	"context"
	"os"
	"os/exec"
	"sync"
	"time"

	"golang.org/x/tools/go/packages"

	"github.com/golyze/golyze/internal/tempdir"
)

// running is held while a go command runs, and for good once golyze ends.
var running sync.Mutex

// notEnding is cancelled by endCommands, which ends the go command that runs, waits
// for it, and keeps others from starting.
var notEnding, endCommands = func() (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	return ctx, sync.OnceFunc(func() { cancel(); running.Lock() })
}()

// ownTemp has the go commands and go/packages keep their temporary files in a
// directory that is gone after remove, or once a signal ends golyze. A build of
// the go command would make a removed directory again, so it has to end first.
func ownTemp() (dir string, remove func(), err error) {
	return tempdir.Own("golyze-rules-", endCommands)
}

// run is cmd.Run for a cmd made by command.
func run(cmd *exec.Cmd) error {
	running.Lock()
	defer running.Unlock()
	return cmd.Run()
}

func command(args ...string) *exec.Cmd {
	//golyze:ignore local/gocommand it ends in its own way, below
	cmd := exec.CommandContext(notEnding, "go", args...)
	// Killed, it would leave the commands that it runs.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// loadAll is packages.Load.
func loadAll(cfg *packages.Config, patterns ...string) ([]*packages.Package, error) {
	running.Lock()
	defer running.Unlock()
	cfg.Context = notEnding
	return packages.Load(cfg, patterns...)
}
