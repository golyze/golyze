package worker

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/worker/realstdout"
)

// heldEnv is the file that Exec leaves open for KeepHeld.
const heldEnv = "GOLYZE_HELD_FILE"

// held are the files that keep binaries in the cache until this process ends,
// by binary: nil where files cannot be locked.
var held = struct {
	sync.Mutex
	files map[string]*os.File
}{files: map[string]*os.File{}}

// Hold is Build, and keeps the binary in the cache for as long as this process
// runs. macOS kills a process whose file goes while it starts, and golyze starts
// its own binary again, for --new, and reads its Info.
func Hold(o Options) (string, error) {
	for range 5 {
		bin, err := Build(o)
		if err != nil {
			return "", err
		}
		if hold(bin) {
			return bin, nil
		}
		// Another run has just removed it.
	}
	return "", errors.New("other runs keep removing the golyze with the Go rules from the cache")
}

func hold(bin string) bool {
	held.Lock()
	defer held.Unlock()
	if _, ok := held.files[bin]; ok {
		return true
	}
	file, ok := cache.HoldDir(filepath.Dir(bin), binFile)
	if ok {
		held.files[bin] = file
	}
	return ok
}

// Exec turns this process into bin, which Hold returned, with args. It returns
// only when that fails.
func Exec(bin string, args []string) error {
	held.Lock()
	file := held.files[bin]
	held.Unlock()
	env := os.Environ()
	out, err := syscall.Dup(realstdout.File)
	if err != nil {
		return err
	}
	if err := unix.Dup2(2, 1); err != nil {
		return err
	}
	if realstdout.File == 1 {
		// For what is printed about a failure.
		defer func() { _ = unix.Dup2(out, 1) }()
	}
	env = append(env, realstdout.Env+"="+strconv.Itoa(out))
	if file != nil {
		// Unlike file, a duplicate stays open. A process that a rule's init
		// leaves behind has it too, but keeps no other binary.
		fd, err := syscall.Dup(int(file.Fd()))
		if err != nil {
			return err
		}
		env = append(env, heldEnv+"="+strconv.Itoa(fd))
	}
	return &os.PathError{Op: "exec", Path: bin, Err: syscall.Exec(bin, append([]string{bin}, args...), env)}
}

// KeepHeld is called by the golyze that Exec starts. It keeps the file that
// holds its binary from the processes that it starts, which can outlive it.
func KeepHeld() {
	fd, err := strconv.Atoi(os.Getenv(heldEnv))
	_ = os.Unsetenv(heldEnv)
	if err == nil && fd > 2 {
		syscall.CloseOnExec(fd)
	}
}
