package upstream

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
)

// Source is the code of a module at a version, in the module cache.
type Source struct {
	Path, Version, Dir string
	Error              string
	// Origin says which commit the version is. A proxy can leave it out.
	Origin struct{ Hash string }
}

// Fetch downloads modules that the module cache does not have. It fails when
// one of them cannot be read.
func Fetch(modules ...Module) (map[Module]Source, error) {
	if len(modules) == 0 { // the go command would look for a go.mod
		return nil, nil
	}
	args := []string{"mod", "download", "-json"}
	for _, m := range modules {
		args = append(args, m.Module+"@"+m.Version)
	}
	cmd := exec.Command("go", args...)
	// Outside golyze's module, whose replace directives are about the copies.
	cmd.Dir = os.TempDir()
	cmd.Env = append(os.Environ(), "GO111MODULE=on", "GOWORK=off", "GOFLAGS=")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, runErr := cmd.Output()

	found := map[Module]Source{}
	var errs []error
	for dec := json.NewDecoder(bytes.NewReader(out)); ; {
		var s Source
		if err := dec.Decode(&s); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("reading the output of go mod download: %w: %s", err, stderr.String())
		}
		if s.Error != "" {
			errs = append(errs, fmt.Errorf("downloading %s %s: %s", s.Path, s.Version, s.Error))
			continue
		}
		found[Module{s.Path, s.Version}] = s
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	if runErr != nil {
		return nil, fmt.Errorf("go mod download: %w: %s", runErr, stderr.String())
	}
	for _, m := range modules {
		if found[m].Dir == "" {
			return nil, fmt.Errorf("go mod download did not return %s %s", m.Module, m.Version)
		}
	}
	return found, nil
}
