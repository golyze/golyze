package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

// Release is a version of a module. Module differs from the module that was
// asked for when a new major version has a path of its own.
type Release struct {
	Module
	Time time.Time
}

// Untagged reports whether the module has no release, so that this is a commit
// of its default branch.
func (r Release) Untagged() bool { return module.IsPseudoVersion(r.Version) }

// Latest finds the latest release of a module, or the latest commit of its
// default branch when it has none.
func Latest(ctx context.Context, path string) (Release, error) {
	latest, err := query(ctx, path, "latest")
	if err != nil {
		return Release{}, err
	}
	prefix, major, ok := module.SplitPathVersion(path)
	if !ok || strings.HasPrefix(major, ".") { // gopkg.in has a path for each
		return latest, nil
	}
	// The path of v2.0.0+incompatible has no major version.
	n, _ := strconv.Atoi(strings.TrimPrefix(semver.Major(latest.Version), "v"))
	n = max(n, 1)
	// A project can skip a major version.
	const ahead = 3
	for next := n + 1; next <= n+ahead; next++ {
		switch r, err := query(ctx, fmt.Sprintf("%s/v%d", prefix, next), "latest"); {
		case errors.Is(err, errNoModule):
		case err != nil:
			return Release{}, fmt.Errorf("looking for a new major version: %w", err)
		case semver.Prerelease(r.Version) != "": // or a commit, and no release
		default:
			latest, n = r, next
		}
	}
	return latest, nil
}

var errNoModule = errors.New("no such module")

// noModule matches what the go command says when a server answered that it has
// no such module. Every other error can go away, and says nothing.
var noModule = regexp.MustCompile(`: (404 Not Found|410 Gone)\b|: no matching versions for query "latest"`)

// query finds the version of a module that a version query stands for, such as
// latest or the name of a branch.
func query(ctx context.Context, path, version string) (Release, error) {
	var out []byte
	err := retry(ctx, func() (err error) {
		out, err = goCommand(ctx, "list", "-m", "-json", path+"@"+version)
		if err != nil && noModule.MatchString(err.Error()) {
			return fmt.Errorf("%w: %w", errNoModule, err)
		}
		return err
	})
	if err != nil {
		return Release{}, err
	}
	var m struct {
		Path, Version string
		Time          time.Time
	}
	if err := json.Unmarshal(out, &m); err != nil {
		return Release{}, fmt.Errorf("reading the output of go list -m %s@%s: %w", path, version, err)
	}
	return Release{Module: Module{Module: m.Path, Version: m.Version}, Time: m.Time}, nil
}

// goCommand runs go outside golyze's module, whose replace directives are about
// the copies.
func goCommand(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.WaitDelay = 5 * time.Second // for a git that keeps the output open
	cmd.Dir = os.TempDir()
	cmd.Env = append(os.Environ(), "GO111MODULE=on", "GOWORK=off", "GOFLAGS=")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		err = fmt.Errorf("go %s: %w: %s", strings.Join(args[:min(len(args), 2)], " "), errors.Join(ctx.Err(), err), strings.TrimSpace(stderr.String()))
	}
	return out, err
}

// retryWait is the time between two attempts.
var retryWait = 10 * time.Second

// retry runs f up to three times, since an error of the network would open an
// issue. An answer that there is no module is not tried again.
func retry(ctx context.Context, f func() error) error {
	var err error
	for i := range 3 {
		if i > 0 {
			select {
			case <-ctx.Done():
				return err
			case <-time.After(retryWait):
			}
		}
		if err = f(); err == nil || errors.Is(err, errNoModule) || ctx.Err() != nil {
			return err
		}
	}
	return err
}
