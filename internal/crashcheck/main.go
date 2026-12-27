// Command crashcheck lints the Go files that the tests of other projects hold,
// each as a package of its own, with every built-in rule. A linter gets code
// there that its own tests never show it, and golyze has crashed on such code.
// The files are those below the testdata directories of the modules that go.mod
// requires directly and of go/types. It runs from the repository's root.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/upstream"
)

// knownFile lists the failures that are accepted for now.
const knownFile = "internal/crashcheck/known.yaml"

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "crashcheck: %q\n", err.Error())
		os.Exit(1)
	}
}

// source is one file to lint.
type source struct {
	// name is what stays the same across versions of the module:
	// <module>/<path>, or GOROOT/<path>.
	name, path string
	// dir is the directory that the file is a package of.
	dir string
}

// failure is a file that golyze does not survive.
type failure struct {
	File string `yaml:"file"`
	// Error is a part of what golyze says about it, so that another failure of
	// the same file does not pass for this one.
	Error string `yaml:"error"`
}

func run() error {
	sources, err := collect()
	if err != nil {
		return err
	}
	known, err := readKnown(knownFile)
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "crashcheck-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()
	g, err := build(work)
	if err != nil {
		return err
	}
	fmt.Printf("%d files\n", len(sources))

	problems, err := findFailures(g.lint, sources, known)
	if err != nil {
		return err
	}
	for _, p := range problems {
		fmt.Printf("\n%s\n", p)
	}
	if len(problems) > 0 {
		return fmt.Errorf("%d problems", len(problems))
	}
	return nil
}

// collect finds the files in the module cache and in GOROOT.
func collect() ([]source, error) {
	data, err := os.ReadFile("go.mod")
	if err != nil {
		return nil, err
	}
	mod, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		return nil, err
	}
	// The version that is required, not what a replace puts there: a copy in
	// internal/third_party leaves out the tests of upstream.
	var modules []upstream.Module
	for _, r := range mod.Require {
		if !r.Indirect {
			modules = append(modules, upstream.Module{Module: r.Mod.Path, Version: r.Mod.Version})
		}
	}
	fetched, err := upstream.Fetch(modules...)
	if err != nil {
		return nil, err
	}
	var out []source
	for _, m := range modules {
		found, err := testFiles(fetched[m].Dir, m.Module)
		if err != nil {
			return nil, err
		}
		out = append(out, found...)
	}
	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return nil, fmt.Errorf("go env GOROOT: %w", err)
	}
	types := "src/internal/types/testdata"
	found, err := testFiles(filepath.Join(strings.TrimSpace(string(goroot)), types), "GOROOT/"+types)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, fmt.Errorf("no test files in GOROOT/%s", types)
	}
	out = append(out, found...)
	for i := range out {
		out[i].dir = "p" + strconv.Itoa(i)
	}
	return out, nil
}

// testFiles lists the Go files below root that are in a testdata directory, or
// all of them when root is in one.
func testFiles(root, name string) ([]source, error) {
	var out []source
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		if !slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "testdata") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		out = append(out, source{name: name + "/" + filepath.ToSlash(rel), path: path})
		return nil
	})
	return out, err
}

func readKnown(path string) ([]failure, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []failure
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for _, k := range out {
		if k.File == "" || k.Error == "" {
			return nil, fmt.Errorf("%s: an entry needs file and error", path)
		}
	}
	return out, nil
}

// linter runs golyze on the sources, each as a package, and says how it failed,
// or "" when it did not.
type linter func(sources []source) (failed string, err error)

// findFailures lints every source, and returns what is wrong: a failure that
// known does not have, and an entry of known that does not happen.
func findFailures(lint linter, sources []source, known []failure) (problems []string, err error) {
	byName := map[string]source{}
	for _, s := range sources {
		byName[s.name] = s
	}
	skip := map[string]bool{}
	for _, k := range known {
		s, ok := byName[k.File]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s has %s, which is not among the files: remove the entry", knownFile, k.File))
			continue
		}
		failed, err := lint([]source{s})
		if err != nil {
			return nil, err
		}
		switch {
		case failed == "":
			problems = append(problems, fmt.Sprintf("%s no longer fails: remove it from %s", k.File, knownFile))
		case !strings.Contains(failed, k.Error):
			problems = append(problems, fmt.Sprintf("%s fails in another way than %s says:\n%s", k.File, knownFile, failed))
			skip[k.File] = true
		default:
			skip[k.File] = true
		}
	}
	var rest []source
	for _, s := range sources {
		if !skip[s.name] {
			rest = append(rest, s)
		}
	}
	// halve looks for the packages of a group that golyze fails on.
	var halve func(group []source) error
	halve = func(group []source) error {
		failed, err := lint(group)
		if err != nil || failed == "" {
			return err
		}
		if len(group) == 1 {
			problems = append(problems, fmt.Sprintf("%s:\n%s", group[0].name, failed))
			return nil
		}
		before := len(problems)
		for _, half := range [][]source{group[:len(group)/2], group[len(group)/2:]} {
			if err := halve(half); err != nil {
				return err
			}
		}
		// Neither half fails alone.
		if len(problems) == before {
			names := make([]string, len(group))
			for i, s := range group {
				names[i] = s.name
			}
			problems = append(problems, fmt.Sprintf("only together:\n%s\n%s", strings.Join(names, "\n"), failed))
		}
		return nil
	}
	if err := halve(rest); err != nil {
		return nil, err
	}
	return problems, nil
}

// golyze is the built binary and where it works.
type golyze struct{ work, binary, config, goMod string }

// build builds golyze from the working tree.
func build(work string) (*golyze, error) {
	g := &golyze{work: work, binary: filepath.Join(work, "golyze")}
	cmd := exec.Command("go", "build", "-o", g.binary, "./cmd/golyze")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("building golyze: %w", err)
	}
	var config strings.Builder
	config.WriteString("rules:\n")
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			if !c.AlwaysOn {
				fmt.Fprintf(&config, "  %s: error\n", c.ID())
			}
		}
	}
	g.config = config.String()
	data, err := os.ReadFile("go.mod")
	if err != nil {
		return nil, err
	}
	mod, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		return nil, err
	}
	g.goMod = "module crashcheck\n\ngo " + mod.Go.Version + "\n"
	return g, nil
}

func (g *golyze) lint(sources []source) (string, error) {
	dir := filepath.Join(g.work, "module")
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	files := map[string][]byte{"go.mod": []byte(g.goMod), ".golyze.yaml": []byte(g.config)}
	for _, s := range sources {
		data, err := os.ReadFile(s.path)
		if err != nil {
			return "", err
		}
		// Another name, so that one like x_windows.go is built here too.
		file := s.dir + "/x.go"
		if strings.HasSuffix(s.path, "_test.go") {
			file = s.dir + "/x_test.go"
		}
		files[file] = data
	}
	for name, data := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return "", err
		}
	}
	env := append(os.Environ(),
		"GOWORK=off", "GOFLAGS=", "GOPROXY=off",
		"GOLYZE_CACHE="+filepath.Join(g.work, "cache"), "GOLYZE_STATE="+filepath.Join(g.work, "state"))
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(g.binary, "run", "--no-cache", "--format=json", "./...")
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, env, &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return "", err
	}
	return read(cmd.ProcessState.ExitCode(), stdout.Bytes(), stderr.String()), nil
}

// read says how a run that ended so failed, or "" when it did not. code is -1
// when a signal ended golyze.
func read(code int, stdout []byte, stderr string) string {
	// The first lines have the message, and the trace after it can be long.
	fail := func(what string) string {
		lines := strings.Split(strings.TrimSpace(stderr), "\n")
		return what + "\n" + strings.Join(lines[:min(len(lines), 40)], "\n")
	}
	if code != 0 && code != 1 {
		return fail(fmt.Sprintf("golyze ended with exit code %d", code))
	}
	if strings.Contains(stderr, "panic: ") || strings.Contains(stderr, "fatal error: ") {
		return fail("golyze printed a panic")
	}
	var report map[string]any
	if err := json.Unmarshal(stdout, &report); err != nil {
		return fail(fmt.Sprintf("golyze printed JSON that cannot be read: %v", err))
	}
	return ""
}
