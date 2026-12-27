//go:build !unix

package load

import (
	"os"
	"os/exec"
)

func killGroup(*exec.Cmd) {}

func raise(os.Signal) { os.Exit(1) }
