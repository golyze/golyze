package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Source is the code of a module at a version, in the module cache.
type Source struct {
	Path, Version, Dir string
	Error              string
	// Origin says where the version is in version control. A proxy can leave it
	// out.
	Origin struct{ URL, Ref, Hash string }
}

// Fetch downloads modules that the module cache does not have. It fails when
// one of them cannot be read.
func Fetch(modules ...Module) (map[Module]Source, error) {
	if len(modules) == 0 { // the go command would look for a go.mod
		return nil, nil
	}
	return fetch(context.Background(), modules...)
}

func fetch(ctx context.Context, modules ...Module) (map[Module]Source, error) {
	args := []string{"mod", "download", "-json"}
	for _, m := range modules {
		args = append(args, m.Module+"@"+m.Version)
	}
	out, runErr := goCommand(ctx, args...)

	found := map[Module]Source{}
	var errs []error
	for dec := json.NewDecoder(bytes.NewReader(out)); ; {
		var s Source
		if err := dec.Decode(&s); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("reading the output of go mod download: %w", errors.Join(err, runErr))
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
		return nil, runErr
	}
	for _, m := range modules {
		if found[m].Dir == "" {
			return nil, fmt.Errorf("go mod download did not return %s %s", m.Module, m.Version)
		}
	}
	return found, nil
}
