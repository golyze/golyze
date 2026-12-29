// Package tempdir makes temporary directories that are gone after golyze, also
// when a signal ends it.
package tempdir

import (
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

var made struct {
	sync.Mutex
	dirs    map[string]bool
	signals chan os.Signal // notified while there are some
	ended   bool
}

// Make makes a directory with a name as os.MkdirTemp gives it, and returns what
// removes it. What is still being written then must not bring it back: make the
// directories in it with MkdirIn, and have commands write by relative names.
func Make(pattern string) (dir string, remove func(), err error) {
	made.Lock()
	defer made.Unlock()
	if made.ended {
		return "", nil, errors.New("golyze is ending")
	}
	// Before there is anything to leave: the handler waits for the lock.
	if len(made.dirs) == 0 {
		made.dirs, made.signals = map[string]bool{}, make(chan os.Signal, 1)
		for _, s := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
			// nohup ignores one, and Notify would undo that.
			if !signal.Ignored(s) {
				signal.Notify(made.signals, s)
			}
		}
		go endOnSignal(made.signals)
	}
	if dir, err = os.MkdirTemp("", pattern); err != nil {
		releaseIfNone()
		return "", nil, err
	}
	made.dirs[dir] = true
	return dir, func() {
		made.Lock()
		defer made.Unlock()
		if made.dirs[dir] {
			Remove(dir)
			delete(made.dirs, dir)
			releaseIfNone()
		}
	}, nil
}

// MkdirIn makes the directory name, which is somewhere in dir, and those between
// them. os.MkdirAll would also make dir, which a signal can have removed.
func MkdirIn(dir, name string) error {
	rel, err := filepath.Rel(dir, name)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	return errors.Join(root.MkdirAll(rel, 0o755), root.Close())
}

// releaseIfNone stops the handling of signals when there is no directory. The
// caller holds the lock.
func releaseIfNone() {
	if len(made.dirs) == 0 {
		signal.Stop(made.signals)
		close(made.signals)
	}
}

// endOnSignal removes the directories and then lets the signal end golyze.
func endOnSignal(signals chan os.Signal) {
	s, ok := <-signals
	if !ok {
		return
	}
	// Held while golyze ends, so that it does not report what is missing now.
	made.Lock()
	defer made.Unlock()
	removeAll()
	signal.Stop(signals)
	Raise(s)
	// Another handler of the signal can keep golyze running.
	time.Sleep(100 * time.Millisecond)
}

// RemoveAll removes every directory and lets no other be made. It is for a
// process that is about to end.
func RemoveAll() {
	made.Lock()
	defer made.Unlock()
	made.ended = true
	removeAll()
}

func removeAll() {
	for dir := range made.dirs {
		Remove(dir)
	}
}

// Remove removes a directory in which commands that were just ended can still
// make a file, for which os.RemoveAll fails.
func Remove(dir string) {
	for range 100 {
		if os.RemoveAll(dir) == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}
