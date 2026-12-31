package worker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/golyze/golyze/internal/load"
)

// userGo returns the directory of the user's Go. The linker writes it into a binary as
// the runtime.GOROOT of the rules, which look for the standard library there. It finds
// the directory as the go command does, since a run without changes starts none, and
// asks only where a setting, or a wrapper in place of go, can lead to another Go.
func userGo(env []string) string {
	set := map[string]string{}
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		set[name] = value // as for a process, the last one counts
	}
	file, _ := load.UserSettings("")
	choice := set["GOTOOLCHAIN"]
	if (choice == "" || choice == "auto" || choice == "local") && !strings.Contains(file, "GOTOOLCHAIN=") && !strings.Contains(file, "GOROOT=") {
		if dir := set["GOROOT"]; dir != "" {
			return filepath.Clean(dir)
		}
		if dir := gorootOf("go"); dir != "" {
			return dir
		}
	}
	// Without an answer, the build or the run says what is wrong with go.
	if out, err := goEnv(context.Background(), env, "GOROOT"); err == nil {
		return out[0]
	}
	return ""
}

// gorootOf returns the directory of the Go that the command go belongs to, or "" when
// it is in none.
func gorootOf(command string) string {
	path, err := exec.LookPath(command)
	if err != nil {
		return ""
	}
	// A link such as /usr/local/go can lead to another Go later.
	if path, err = filepath.EvalSymlinks(path); err != nil {
		return ""
	}
	dir := filepath.Dir(filepath.Dir(path))
	if fi, err := os.Stat(filepath.Join(dir, "pkg", "tool")); err != nil || !fi.IsDir() {
		return ""
	}
	return dir
}
