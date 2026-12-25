package linterinput

import (
	"os"
	"os/exec"
	"path/filepath"
)

func reads(p string) {
	_, _ = os.ReadFile(p)           // want "The cache does not see"
	_, _ = os.Getwd()               // want "The cache does not see"
	_, _ = filepath.EvalSymlinks(p) // want "The cache does not see"
	_ = exec.Command("go", "env")   // want "The cache does not see"
}

func join(dir, p string) string { return filepath.Join(dir, p) }

func remove(p string) error { return os.Remove(p) }
