package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/worker"
)

// runWithGoRules runs the command in the golyze built with the repository's
// Go rules in place of this one, when the configuration enables any.
func runWithGoRules(cfg *config.Config, command string, args []string, stdout, stderr io.Writer) (int, bool) {
	dirs, err := engine.GoRuleDirs(cfg)
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 2, true
	}
	if len(dirs) == 0 {
		return 0, false
	}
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
		return 2, true
	}
	cmd := exec.Command(bin, append(strings.Fields(command), args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, stdout, stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), true
		}
		fmt.Fprintln(stderr, "golyze:", err)
		return 3, true
	}
	return 0, true
}
