package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/golyze/golyze/internal/gocmd"
	"github.com/golyze/golyze/internal/linters"
)

// class is a way in which golyze differs from the go command.
type class int

const (
	crashes class = iota
	hangs
	passes
	refuses
	fails
	elsewhere
	classes
)

func (c class) String() string {
	return [...]string{
		crashes:   "golyze crashes",
		hangs:     "golyze does not end",
		passes:    "go rejects it and golyze passes",
		refuses:   "go builds it and golyze reports a type error",
		fails:     "go builds it and golyze does not finish the run",
		elsewhere: "both reject it, at places that have no line in common",
	}[c]
}

// key is the name of c in the file of known differences.
func (c class) key() string {
	return [...]string{crashes: "crashes", hangs: "hangs", passes: "passes", refuses: "refuses", fails: "fails", elsewhere: "elsewhere"}[c]
}

type difference struct {
	class              class
	name               string
	goSays, golyzeSays string
}

// place is a line of a file.
type place struct {
	file string
	line int
}

// said is what the go command or golyze says about a module or a package.
type said struct {
	rejected bool
	places   map[place]bool
	lines    []string
}

func (s *said) add(text string, at ...place) {
	s.rejected = true
	if s.places == nil {
		s.places = map[place]bool{}
	}
	for _, p := range at {
		s.places[p] = true
	}
	s.lines = append(s.lines, strings.ReplaceAll(strings.TrimSpace(text), "\n", " | "))
}

type tools struct {
	work, goCmd, golyze, config, truth string
	env                                []string
	compared                           atomic.Int64
	limit                              time.Duration // for one command
}

func newTools(work, binary string) (*tools, error) {
	out, err := gocmd.In{}.Output(context.Background(), "env", "GOROOT", "GOCACHE")
	if err != nil {
		return nil, fmt.Errorf("go env: %w", err)
	}
	goroot, rest, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	t := &tools{work: work, goCmd: filepath.Join(goroot, "bin", "go"), golyze: binary, config: filepath.Join(work, "golyze.yaml")}
	// What go test runs the test binaries with, to only build them.
	if t.truth, err = exec.LookPath("true"); err != nil {
		return nil, err
	}
	if binary == "" {
		t.golyze = filepath.Join(work, "golyze")
		if _, err := (gocmd.In{}).Output(context.Background(), "build", "-o", t.golyze, "./cmd/golyze"); err != nil {
			return nil, fmt.Errorf("building golyze: %w", err)
		}
	} else if t.golyze, err = filepath.Abs(binary); err != nil {
		return nil, err
	}
	// Every rule, since one can crash on code that only these tests have.
	var config strings.Builder
	config.WriteString("rules:\n")
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			if !c.AlwaysOn {
				fmt.Fprintf(&config, "  %s: error\n", c.ID())
			}
		}
	}
	if err := os.WriteFile(t.config, []byte(config.String()), 0o644); err != nil {
		return nil, err
	}
	home := filepath.Join(work, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		return nil, err
	}
	t.env = []string{
		"PATH=" + filepath.Dir(t.goCmd) + string(filepath.ListSeparator) + os.Getenv("PATH"),
		"HOME=" + home,
		"GOCACHE=" + strings.TrimSpace(rest),
		"GOPATH=" + filepath.Join(home, "go"),
		"GOLYZE_CACHE=" + filepath.Join(home, "cache"),
		"GOLYZE_STATE=" + filepath.Join(home, "state"),
		// Both commands see the same modules on every machine.
		"GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOENV=off", "GOFLAGS=", "GOWORK=",
	}
	return t, nil
}

func (t *tools) run(dir string, env []string, name string, args ...string) (stdout, stderr string, code int, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), t.limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	var out, errs bytes.Buffer
	cmd.Dir, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = dir, &out, &errs, 5*time.Second
	cmd.Env = append(append(slices.Clone(t.env), env...), "PWD="+dir)
	err = cmd.Run()
	if ctx.Err() != nil {
		return out.String(), errs.String(), -1, ctx.Err()
	}

	if _, ok := errors.AsType[*exec.ExitError](err); ok {
		err = nil
	}
	return out.String(), errs.String(), cmd.ProcessState.ExitCode(), err
}

var (
	// at is the place in front of an error of the go command.
	at = regexp.MustCompile(`^(?:vet: |# )?((?:[A-Za-z]:)?[^:\s][^:]*):(\d+)(?::\d+)?: `)
	// link finds the errors of the linker, which golyze does not report: the Go code
	// can be checked without them.
	link = regexp.MustCompile(`function main is undeclared in the main package|relocation target .* not defined|\blink: |^ld: |clang: error: linker|ld returned`)
	// onlyTests is no error for golyze, which also lints a package of tests.
	onlyTests = regexp.MustCompile(`: no non-test Go files in `)
	// ifaceassert is the only check that go vet makes here. It makes one at least.
	ifaceassert = regexp.MustCompile(`impossible (interface-to-interface )?type assertion`)
)

// runGo asks the go command about the targets.
func (t *tools) runGo(dir string, env, targets []string, tests bool) *said {
	s := &said{}
	commands := [][]string{
		append([]string{"build", "-p=3", "-gcflags=-e", "-o", os.DevNull}, targets...),
		append([]string{"vet", "-p=3", "-ifaceassert"}, targets...),
	}
	if tests {
		commands = append(commands, append([]string{"test", "-p=3", "-vet=off", "-run=^$", "-exec=" + t.truth}, targets...))
	}
	for _, args := range commands {
		stdout, stderr, code, err := t.run(dir, env, t.goCmd, args...)
		if err != nil {
			s.add(fmt.Sprintf("go %s: %v", args[0], err))
			continue
		}
		if code == 0 {
			continue
		}
		out := stderr
		if args[0] == "test" {
			out += stdout
		}
		said, pkg := false, ""
		for line := range strings.Lines(out) {
			line = strings.TrimRight(line, "\n")
			if name, ok := strings.CutPrefix(line, "# "); ok {
				if !strings.HasPrefix(name, "[") {
					pkg = "[" + name + "] "
				}
				continue
			}
			if line == "" || ifaceassert.MatchString(line) || strings.HasPrefix(line, "go: warning:") || strings.HasPrefix(line, "ok ") || strings.HasPrefix(line, "?") {
				continue
			}
			said = true
			if onlyTests.MatchString(line) || link.MatchString(line) {
				continue
			}
			if p, ok := placeOf(line, dir); ok {
				s.add(args[0]+": "+pkg+line, p)
			} else {
				s.add(args[0] + ": " + pkg + line)
			}
		}
		if !said && args[0] != "vet" {
			s.add(fmt.Sprintf("go %s: exit code %d", args[0], code))
		}
	}
	return s
}

func placeOf(line, dir string) (place, bool) {
	m := at.FindStringSubmatch(line)
	if m == nil {
		return place{}, false
	}
	n, _ := strconv.Atoi(m[2])
	file := m[1]
	if !filepath.IsAbs(file) {
		file = filepath.Join(dir, file)
	}
	return place{file, n}, true
}

// golyzeSaid is what golyze says, with how it ended.
type golyzeSaid struct {
	said
	crashed, hung, unfinished bool
}

func (t *tools) runGolyze(dir string, env, targets []string) *golyzeSaid {
	s := &golyzeSaid{}
	stdout, stderr, code, err := t.run(dir, env, t.golyze, append([]string{"run", "--no-cache", "-j=3", "--format=json", "--config=" + t.config}, targets...)...)
	if err != nil {
		s.hung = errors.Is(err, context.DeadlineExceeded)
		s.crashed = !s.hung
		s.add(fmt.Sprintf("%v\n%s", err, stderr))
		return s
	}
	var result struct {
		Issues []struct {
			FromLinter, Text string
			Pos              struct {
				Filename string
				Line     int
			}
		}
	}
	bad := json.Unmarshal([]byte(stdout), &result)
	for _, i := range result.Issues {
		if i.FromLinter == "typecheck" {
			file := i.Pos.Filename
			if !filepath.IsAbs(file) {
				file = filepath.Join(dir, file)
			}
			s.add(fmt.Sprintf("%s:%d: %s", file, i.Pos.Line, i.Text), place{file, i.Pos.Line})
		}
	}
	switch {
	case code < 0 || strings.Contains(stderr, "panic:") || strings.Contains(stderr, "fatal error:") || strings.Contains(stderr, "goroutine "):
		s.crashed = true
		s.add(stderr)
	case code > 1 || bad != nil:
		s.unfinished = true
		s.add(stderr)
	}
	return s
}

// classify says how golyze differs from the go command, if it does.
func classify(name string, g *said, z *golyzeSaid) []difference {
	d := difference{name: name, goSays: strings.Join(g.lines, "\n"), golyzeSays: strings.Join(z.lines, "\n")}
	switch {
	case z.crashed:
		d.class = crashes
	case z.hung:
		d.class = hangs
	case g.rejected && !z.rejected:
		d.class = passes
	case !g.rejected && z.unfinished:
		d.class = fails
	case !g.rejected && z.rejected:
		d.class = refuses
	case g.rejected && !z.unfinished && len(g.places) > 0 && !common(g, z):
		d.class = elsewhere
	default:
		return nil
	}
	return []difference{d}
}

// named finds the places in the text of a finding at an import, which says what is
// wrong in the package behind it.
var named = regexp.MustCompile(`([^\s/:()]+\.go):(\d+):\d+: `)

// common reports whether golyze names a line that the go command does.
func common(g *said, z *golyzeSaid) bool {
	short := map[place]bool{}
	for p := range g.places {
		if z.places[p] {
			return true
		}
		short[place{filepath.Base(p.file), p.line}] = true
	}
	for _, m := range named.FindAllStringSubmatch(strings.Join(z.lines, "\n"), -1) {
		if n, _ := strconv.Atoi(m[2]); short[place{m[1], n}] {
			return true
		}
	}
	return false
}

// compare asks both about the same targets in dir.
func (t *tools) compare(name, dir string, env, targets []string) []difference {
	t.compared.Add(1)
	// golyze first, as go build can write go.mod and go.sum.
	z := t.runGolyze(dir, env, targets)
	return classify(name, t.runGo(dir, env, targets, hasFile(dir, "_test.go")), z)
}

// hasFile reports whether a file whose name ends like this is below dir.
func hasFile(dir, suffix string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, suffix) {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}
