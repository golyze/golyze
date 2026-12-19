package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// useToolchain downloads the Go release the corpus pins into the corpus's
// module cache and runs every child with it first on PATH. Running it directly
// avoids GOTOOLCHAIN switching, which would add a re-exec to every `go` call
// golangci-lint makes.
func useToolchain(c *Corpus, w Workdir) error {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GOROOT=") {
			env = append(env, kv)
		}
	}
	env = append(env, "GOTOOLCHAIN=go"+c.Go, "GOMODCACHE="+w.modcache(), "GOFLAGS=", "GOWORK=off")
	out, err := output("", env, "go", "env", "GOROOT")
	if err != nil {
		return fmt.Errorf("resolve go%s: %w", c.Go, err)
	}
	c.goroot = strings.TrimSpace(string(out))
	if !fileExists(filepath.Join(c.goroot, "bin", "go")) {
		return fmt.Errorf("go%s: no go binary under %s", c.Go, c.goroot)
	}
	got, err := output("", c.env(w, Repo{}, nil), "go", "env", "GOVERSION")
	if err != nil {
		return err
	}
	if v := strings.TrimSpace(string(got)); v != "go"+c.Go {
		return fmt.Errorf("toolchain is %s, corpus pins go%s", v, c.Go)
	}
	return nil
}
