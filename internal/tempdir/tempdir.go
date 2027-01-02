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
	dirs    map[string]func() // to what to do before it is removed
	signals chan os.Signal    // notified while there are some
	ended   bool
}

// Make makes a directory with a name as os.MkdirTemp gives it, and returns what
// removes it. What is still being written then must not bring it back: make the
// directories in it with MkdirIn, and have commands write by relative names.
func Make(pattern string) (dir string, remove func(), err error) {
	return makeIn("", pattern, func() {})
}

// MakeIn is Make for a directory in parent, or in the one for temporary files when
// parent is empty.
func MakeIn(parent, pattern string) (dir string, remove func(), err error) {
	return makeIn(parent, pattern, func() {})
}

// MakeFor is MakeIn for a command that writes in the directory. When a signal ends golyze,
// end is called first: it ends the command, which could make the directory again.
func MakeFor(parent, pattern string, end func()) (dir string, remove func(), err error) {
	return makeIn(parent, pattern, end)
}

func makeIn(parent, pattern string, end func()) (dir string, remove func(), err error) {
	made.Lock()
	defer made.Unlock()
	if made.ended {
		return "", nil, errors.New("golyze is ending")
	}
	// Before there is anything to leave: the handler waits for the lock.
	if len(made.dirs) == 0 {
		made.dirs, made.signals = map[string]func(){}, make(chan os.Signal, 1)
		for _, s := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
			// nohup ignores one, and Notify would undo that.
			if !signal.Ignored(s) {
				signal.Notify(made.signals, s)
			}
		}
		go endOnSignal(made.signals)
	}
	//golyze:ignore local/tempdir this package removes it
	if dir, err = os.MkdirTemp(parent, pattern); err != nil {
		releaseIfNone()
		return "", nil, err
	}
	made.dirs[dir] = end
	return dir, func() {
		made.Lock()
		defer made.Unlock()
		if _, ok := made.dirs[dir]; ok {
			Remove(dir)
			delete(made.dirs, dir)
			releaseIfNone()
		}
	}, nil
}

// Own is Make for a directory that also takes the other temporary files of this
// process and of the commands that it starts, until remove is called. It is for
// libraries that make such files by themselves, as go/packages does for an
// overlay. The environment belongs to the whole process, so nothing else may need
// it meanwhile. When a signal ends golyze, end is called first: it ends what could
// make the directory again.
func Own(pattern string, end func()) (dir string, remove func(), err error) {
	dir, removeDir, err := makeIn("", pattern, end)
	if err != nil {
		return "", nil, err
	}
	var restore []func() error
	remove = func() {
		for _, f := range restore {
			_ = f()
		}
		removeDir()
	}
	for _, name := range []string{"TMPDIR", "GOTMPDIR"} {
		was, set := os.LookupEnv(name)
		if set {
			restore = append(restore, func() error { return os.Setenv(name, was) })
		} else {
			restore = append(restore, func() error { return os.Unsetenv(name) })
		}
		if err := os.Setenv(name, dir); err != nil {
			remove()
			return "", nil, err
		}
	}
	return dir, remove, nil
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
	for _, end := range made.dirs {
		end()
	}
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
