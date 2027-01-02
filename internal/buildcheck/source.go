package main

import (
	"bytes"
	"context"
	"fmt"
	"go/version"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// fetchSource gets the directories with inputs of the Go release that is installed.
// Its distribution lacks test/.
func fetchSource(ctx context.Context, work, version string) (string, error) {
	dir := filepath.Join(work, "go")
	for _, args := range [][]string{
		{"clone", "--quiet", "--depth=1", "--filter=blob:none", "--sparse", "--branch=" + version, "https://github.com/golang/go", dir},
		{"-C", dir, "sparse-checkout", "set", strings.TrimSuffix(testDir, "/"), strings.TrimSuffix(typesDir, "/"), strings.TrimSuffix(scriptDir, "/")},
	} {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.fsmonitor=false", "-c", "advice.detachedHead=false"}, args...)...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("git %s: %w\n%s", args[0], err, stderr.Bytes())
		}
	}
	return dir, nil
}

// goVersion is the language version of the installed Go, which runs this command.
func goVersion() string { return strings.TrimPrefix(version.Lang(runtime.Version()), "go") }
