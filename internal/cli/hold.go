package cli

import (
	"os"
	"os/signal"
	"syscall"
)

// signalsHeld is where a test sends a signal to golyze.
var signalsHeld = func() {}

// holdSignals keeps the signals that stop golyze from ending it until release is
// called, so that a command writes all of its files or none.
func holdSignals() (release func()) {
	// Nobody receives from it: the command ends by itself once it has written.
	held := make(chan os.Signal, 1)
	signal.Notify(held, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	signalsHeld()
	return func() { signal.Stop(held) }
}
