package upstream

import (
	"bytes"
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
func Latest(path string) (Release, error) {
	latest, err := query(path)
	if err != nil {
		return Release{}, err
	}
	for {
		next := nextMajor(latest.Module.Module, latest.Version)
		if next == "" {
			return latest, nil
		}
		switch r, err := query(next); {
		case errors.Is(err, errNoModule):
			return latest, nil
		case err != nil:
			return Release{}, fmt.Errorf("looking for a new major version: %w", err)
		case r.Untagged():
			return latest, nil
		default:
			latest = r
		}
	}
}

// nextMajor returns the path of the major version after the one at version, or
// "" when major versions have no path of their own.
func nextMajor(path, version string) string {
	prefix, major, ok := module.SplitPathVersion(path)
	if !ok || strings.HasPrefix(major, ".") { // gopkg.in
		return ""
	}
	n := 1
	if major != "" {
		n, _ = strconv.Atoi(strings.TrimPrefix(major, "/v"))
	} else if v, err := strconv.Atoi(strings.TrimPrefix(semver.Major(version), "v")); err == nil {
		n = max(n, v) // v2.0.0+incompatible
	}
	return fmt.Sprintf("%s/v%d", prefix, n+1)
}

var errNoModule = errors.New("no such module")

// noModule matches what the go command says when a server answered that it has
// no such module. Every other error can go away, and says nothing.
var noModule = regexp.MustCompile(`: (404 Not Found|410 Gone)\b|: no matching versions for query "latest"`)

func query(path string) (Release, error) {
	var out []byte
	err := retry(func() (err error) {
		out, err = goCommand("list", "-m", "-json", path+"@latest")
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
		return Release{}, fmt.Errorf("reading the output of go list -m %s@latest: %w", path, err)
	}
	return Release{Module: Module{Module: m.Path, Version: m.Version}, Time: m.Time}, nil
}

// goCommand runs go outside golyze's module, whose replace directives are about
// the copies.
func goCommand(args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = os.TempDir()
	cmd.Env = append(os.Environ(), "GO111MODULE=on", "GOWORK=off", "GOFLAGS=")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		err = fmt.Errorf("go %s: %w: %s", strings.Join(args[:min(len(args), 2)], " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, err
}

// retryWait is the time between two attempts.
var retryWait = 10 * time.Second

// retry runs f up to three times, since an error of the network would open an
// issue. An answer that there is no module is not tried again.
func retry(f func() error) error {
	var err error
	for i := range 3 {
		if i > 0 {
			time.Sleep(retryWait)
		}
		if err = f(); err == nil || errors.Is(err, errNoModule) {
			return err
		}
	}
	return err
}
