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
	"time"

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

	start := time.Now()
	clean, problems, err := findFailures(g.lint, sources, known)
	if err != nil {
		return err
	}
	fmt.Printf("first pass: %s\n", time.Since(start).Round(time.Second))

	start = time.Now()
	differences, err := compare(g.lint, clean)
	if err != nil {
		return err
	}
	fmt.Printf("second pass: %s\n", time.Since(start).Round(time.Second))

	problems = append(problems, differences...)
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

// result is what one run of golyze found.
type result struct {
	// findings have one line each, with the file by its source.name.
	findings []string
	// failed says how golyze failed, and is empty when it did not.
	failed string
}

// linter runs golyze on the sources, each as a package, on so many threads, or
// as many as golyze picks for 0.
type linter func(sources []source, threads int) (result, error)

// findFailures lints every source, and returns those that golyze survives and
// what is wrong: a failure that known does not have, and an entry of known
// that does not happen.
func findFailures(lint linter, sources []source, known []failure) (clean []source, problems []string, err error) {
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
		res, err := lint([]source{s}, 0)
		if err != nil {
			return nil, nil, err
		}
		switch {
		case res.failed == "":
			problems = append(problems, fmt.Sprintf("%s no longer fails: remove it from %s", k.File, knownFile))
		case !strings.Contains(res.failed, k.Error):
			problems = append(problems, fmt.Sprintf("%s fails in another way than %s says:\n%s", k.File, knownFile, res.failed))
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
	failed := map[string]bool{}
	// halve looks for the packages of a group that golyze fails on.
	var halve func(group []source) error
	halve = func(group []source) error {
		res, err := lint(group, 0)
		if err != nil || res.failed == "" {
			return err
		}
		if len(group) == 1 {
			failed[group[0].name] = true
			problems = append(problems, fmt.Sprintf("%s:\n%s", group[0].name, res.failed))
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
				failed[s.name] = true
			}
			problems = append(problems, fmt.Sprintf("only together:\n%s\n%s", strings.Join(names, "\n"), res.failed))
		}
		return nil
	}
	if err := halve(rest); err != nil {
		return nil, nil, err
	}
	for _, s := range rest {
		if !failed[s.name] {
			clean = append(clean, s)
		}
	}
	return clean, problems, nil
}

// compare lints the sources on one thread and on eight, and returns what only
// one of the runs says.
func compare(lint linter, sources []source) ([]string, error) {
	var runs [2]result
	for i, threads := range []int{1, 8} {
		res, err := lint(sources, threads)
		if err != nil {
			return nil, err
		}
		if res.failed != "" {
			return []string{fmt.Sprintf("golyze fails with -j %d:\n%s", threads, res.failed)}, nil
		}
		runs[i] = res
	}
	count := map[string]int{}
	for _, f := range runs[0].findings {
		count[f]++
	}
	for _, f := range runs[1].findings {
		count[f]--
	}
	var out []string
	for f, n := range count {
		switch {
		case n > 0:
			out = append(out, "only with -j 1: "+f)
		case n < 0:
			out = append(out, "only with -j 8: "+f)
		}
	}
	slices.Sort(out)
	return out, nil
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

func (g *golyze) lint(sources []source, threads int) (result, error) {
	dir := filepath.Join(g.work, "module")
	if err := os.RemoveAll(dir); err != nil {
		return result{}, err
	}
	files := map[string][]byte{"go.mod": []byte(g.goMod), "golyze.yaml": []byte(g.config)}
	names := map[string]string{}
	for _, s := range sources {
		data, err := os.ReadFile(s.path)
		if err != nil {
			return result{}, err
		}
		// Another name, so that one like x_windows.go is built here too.
		file := s.dir + "/x.go"
		if strings.HasSuffix(s.path, "_test.go") {
			file = s.dir + "/x_test.go"
		}
		files[file] = data
		names[s.dir] = s.name
	}
	for name, data := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return result{}, err
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return result{}, err
		}
	}
	args := []string{"run", "--no-cache", "--format=json"}
	env := append(os.Environ(),
		"GOWORK=off", "GOFLAGS=", "GOPROXY=off",
		"GOLYZE_CACHE="+filepath.Join(g.work, "cache"), "GOLYZE_STATE="+filepath.Join(g.work, "state"))
	if threads > 0 {
		args = append(args, "-j", strconv.Itoa(threads))
		env = append(env, "GOMAXPROCS="+strconv.Itoa(threads))
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(g.binary, append(args, "./...")...)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, env, &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return result{}, err
	}
	return read(cmd.ProcessState.ExitCode(), stdout.Bytes(), stderr.String(), names), nil
}

// read turns the end of a run into its result. code is -1 when a signal ended
// golyze. names are the source names by the directory of their package.
func read(code int, stdout []byte, stderr string, names map[string]string) result {
	// The first lines have the message, and the trace after it can be long.
	fail := func(what string) result {
		lines := strings.Split(strings.TrimSpace(stderr), "\n")
		return result{failed: what + "\n" + strings.Join(lines[:min(len(lines), 40)], "\n")}
	}
	if code != 0 && code != 1 {
		return fail(fmt.Sprintf("golyze ended with exit code %d", code))
	}
	if strings.Contains(stderr, "panic: ") || strings.Contains(stderr, "fatal error: ") {
		return fail("golyze printed a panic")
	}
	var report struct {
		Issues []struct {
			Rule, Text string
			Pos        struct {
				Filename     string
				Line, Column int
			}
		}
	}
	if err := json.Unmarshal(stdout, &report); err != nil {
		return fail(fmt.Sprintf("golyze printed JSON that cannot be read: %v", err))
	}
	var out result
	for _, is := range report.Issues {
		file := is.Pos.Filename
		if name, ok := names[filepath.Base(filepath.Dir(file))]; ok {
			file = name
		}
		out.findings = append(out.findings, fmt.Sprintf("%s:%d:%d: %s: %s", file, is.Pos.Line, is.Pos.Column, is.Rule, is.Text))
	}
	return out
}
