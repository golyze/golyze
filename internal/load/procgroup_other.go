//go:build !unix

package load

import "os/exec"

func killGroup(*exec.Cmd) {}
