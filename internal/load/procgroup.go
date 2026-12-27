package load

import (
	"cmp"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// grouped are the commands that run in a process group of their own.
var grouped struct {
	sync.Mutex
	running map[*exec.Cmd]string // to the directory of their temporary files
	signals chan os.Signal       // notified while some run
	ended   bool
}

// runGroup runs cmd in a process group of its own, so that cancelling it kills
// the processes that it started too. Killed, go and the C compiler leave their
// temporary files, so cmd has a directory of its own for them.
func runGroup(cmd *exec.Cmd) error {
	killGroup(cmd)
	temp, err := startGroup(cmd)
	if err != nil {
		return err
	}
	err = cmd.Wait()
	RemoveTemp(temp) // while a signal still finds it
	grouped.Lock()
	defer grouped.Unlock()
	delete(grouped.running, cmd)
	releaseSignalsIfIdle()
	return err
}

// ownTemp makes a directory in the one that go would use, and has cmd and what
// it starts keep their temporary files there.
func ownTemp(cmd *exec.Cmd) (string, error) {
	env := cmd.Environ()
	lookup := envLookup(Options{Env: env})
	var set string
	_, file := envFile(cmd.Dir)
	for line := range strings.Lines(string(file)) {
		if value, ok := strings.CutPrefix(line, "GOTMPDIR="); ok {
			set = strings.TrimRight(value, "\r\n")
		}
	}
	parent, err := filepath.Abs(cmp.Or(lookup("GOTMPDIR"), set, lookup("TMPDIR"), os.TempDir()))
	if err != nil {
		return "", err
	}
	temp, err := os.MkdirTemp(parent, "golyze-go-")
	if err != nil {
		return "", err
	}
	cmd.Env = append(env, "TMPDIR="+temp, "GOTMPDIR="+temp)
	return temp, nil
}

// startGroup starts cmd with a directory for its temporary files, which it
// returns.
func startGroup(cmd *exec.Cmd) (string, error) {
	grouped.Lock()
	defer grouped.Unlock()
	if grouped.ended {
		return "", errors.New("golyze is ending")
	}
	if grouped.running == nil {
		grouped.running = map[*exec.Cmd]string{}
	}
	// Before there is anything to leave: the handler waits for the lock, so a
	// signal from here on finds the command and its directory.
	if len(grouped.running) == 0 {
		// A signal to the group of golyze does not reach the commands.
		grouped.signals = make(chan os.Signal, 1)
		for _, s := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
			// nohup ignores one, and Notify would undo that.
			if !signal.Ignored(s) {
				signal.Notify(grouped.signals, s)
			}
		}
		go endOnSignal(grouped.signals)
	}
	temp, err := ownTemp(cmd)
	if err == nil {
		if err = cmd.Start(); err != nil {
			RemoveTemp(temp)
		}
	}
	if err != nil {
		releaseSignalsIfIdle()
		return "", err
	}
	grouped.running[cmd] = temp
	return temp, nil
}

// releaseSignalsIfIdle stops the handling of signals when no command runs. The
// caller holds the lock.
func releaseSignalsIfIdle() {
	if len(grouped.running) == 0 {
		signal.Stop(grouped.signals)
		close(grouped.signals)
	}
}

// endOnSignal ends the commands and then lets the signal end golyze.
func endOnSignal(signals chan os.Signal) {
	s, ok := <-signals
	if !ok {
		return
	}
	// Held while golyze ends, so that it does not report the killed commands.
	grouped.Lock()
	defer grouped.Unlock()
	killRunning()
	signal.Stop(signals)
	raise(s)
	// Another handler of the signal can keep golyze running.
	time.Sleep(100 * time.Millisecond)
}

// KillCommands kills the commands that have a process group of their own, and
// starts no other. It is for a process that is about to end with its own group,
// which does not reach them.
func KillCommands() {
	grouped.Lock()
	defer grouped.Unlock()
	grouped.ended = true
	killRunning()
}

func killRunning() {
	for cmd := range grouped.running {
		_ = cmd.Cancel()
	}
	for _, temp := range grouped.running {
		RemoveTemp(temp)
	}
}

// RemoveTemp removes a directory in which commands that were just ended can
// still make a file, for which os.RemoveAll fails.
func RemoveTemp(dir string) {
	for range 100 {
		if os.RemoveAll(dir) == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}
