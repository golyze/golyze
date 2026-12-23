package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/worker"
)

// runWithGoRules turns this process into the golyze built with the
// repository's Go rules, running the command there, when the configuration
// enables any. It then does not return: the output goes to the process's own
// stdout and stderr, and the caller's deferred calls do not run. It returns
// true with the exit code when that fails.
func runWithGoRules(cfg *config.Config, command string, args []string, stderr io.Writer) (int, bool) {
	dirs, err := engine.GoRuleDirs(cfg)
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 2, true
	}
	if len(dirs) == 0 {
		return 0, false
	}
	return execWithGoRules(dirs, command, args, stderr), true
}

// execWithGoRules is runWithGoRules once the rule directories are known. It
// returns only when it fails.
func execWithGoRules(dirs []string, command string, args []string, stderr io.Writer) int {
	cacheDir := cache.DefaultDir()
	if cacheDir == "" {
		cacheDir = filepath.Join(os.TempDir(), "golyze")
	}
	exe, _ := os.Executable()
	id := exe
	if fi, err := os.Stat(exe); err == nil {
		id = fmt.Sprintf("%s %d %d", exe, fi.Size(), fi.ModTime().UnixNano())
	}
	bin, err := worker.Build(worker.Options{CacheDir: cacheDir, RuleDirs: dirs, SourceDir: engine.SourceDir(), BuildID: id})
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 2
	}
	// Not a child process: SIGKILL cannot be passed on, and a rule that never
	// returns would outlive golyze.
	argv := append(append([]string{bin}, strings.Fields(command)...), args...)
	err = syscall.Exec(bin, argv, os.Environ())
	fmt.Fprintln(stderr, "golyze:", &os.PathError{Op: "exec", Path: bin, Err: err})
	return 3
}
