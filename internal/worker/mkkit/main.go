// Command mkkit writes a kit for package worker from the module in the current
// directory, whose main package imports all that a kit has to hold. EXPERIMENT.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/golyze/golyze/internal/worker"
)

func main() {
	if err := run(os.Args[1], os.Args[2], os.Args[3:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(out, main string, flags []string) error {
	args := append([]string{"list", "-export", "-deps", "-json=ImportPath,Export,Standard,Module,Imports,ImportMap"}, flags...)
	args = append(args, ".", "std", "golang.org/x/tools/go/analysis/...", "golang.org/x/tools/go/ssa/...", "golang.org/x/tools/go/ast/...", "golang.org/x/tools/go/types/...")
	cmd := exec.Command("go", args...)
	cmd.Stderr = os.Stderr
	b, err := cmd.Output()
	if err != nil {
		return err
	}
	kit := worker.Kit{Packages: map[string]worker.KitPackage{}}
	if err := os.MkdirAll(filepath.Join(out, "pkg"), 0o755); err != nil {
		return err
	}
	for dec := json.NewDecoder(bytes.NewReader(b)); dec.More(); {
		var p struct {
			ImportPath, Export string
			Standard           bool
			Module             *struct{ Path, Version string }
			Imports            []string
			ImportMap          map[string]string
		}
		if err := dec.Decode(&p); err != nil {
			return err
		}
		if p.Export == "" || p.ImportPath == main || strings.HasPrefix(p.ImportPath, "cmd/") {
			continue
		}
		k := worker.KitPackage{File: fmt.Sprintf("pkg/%d.a", len(kit.Packages)), Standard: p.Standard, Imports: p.Imports}
		if p.Module != nil {
			k.Module, k.Version = p.Module.Path, p.Module.Version
		}
		if err := copyFile(filepath.Join(out, k.File), p.Export); err != nil {
			return err
		}
		kit.Packages[p.ImportPath] = k
	}
	var env struct{ GOTOOLDIR, GOVERSION string }
	if b, err = exec.Command("go", "env", "-json", "GOTOOLDIR", "GOVERSION").Output(); err != nil {
		return err
	}
	if err := json.Unmarshal(b, &env); err != nil {
		return err
	}
	kit.Go = env.GOVERSION
	for _, tool := range []string{"compile", "link"} {
		if err := copyFile(filepath.Join(out, tool), filepath.Join(env.GOTOOLDIR, tool)); err != nil {
			return err
		}
	}
	if b, err = json.Marshal(kit); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "kit.json"), b, 0o644)
}

func copyFile(to, from string) error {
	r, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	w, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, r); err != nil {
		return err
	}
	return w.Close()
}
