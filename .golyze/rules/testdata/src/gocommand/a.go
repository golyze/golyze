package gocommand

import (
	"context"
	"os/exec"
)

const golang = "go"

func run(ctx context.Context, name string) {
	_ = exec.Command("go", "env")                // want `can lack what go says`
	_ = exec.CommandContext(ctx, "go", "env")    // want `can lack what go says`
	_ = exec.CommandContext(ctx, golang, "list") // want `can lack what go says`
	_ = exec.Command("git", "go")
	_ = exec.Command(name, "go")
}
