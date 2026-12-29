package main

import (
	"bufio"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// use is what processes asked the system about a path.
type use struct {
	how how
	by  map[string]bool // the names of the programs
}

type how int

const (
	read    how = 1 << iota // opened a file
	looked                  // asked for its type, times or target
	missing                 // found nothing there
	listed                  // listed a directory
)

func (u use) String() string {
	var names []string
	for i, name := range []string{"read", "looked", "missing", "listed"} {
		if u.how&(1<<i) != 0 {
			names = append(names, name)
		}
	}
	return strings.Join(names, "+") + " by " + strings.Join(slices.Sorted(maps.Keys(u.by)), ",")
}

var (
	// A call that takes a path mostly takes the directory it is relative to,
	// whose path -y adds. The calls without one are of C programs on amd64.
	atCall   = regexp.MustCompile(`^(\w+)\((?:(?:AT_FDCWD|\d+)<([^>]*)>, )?"((?:[^"\\]|\\.)*)"(.*)$`)
	listCall = regexp.MustCompile(`^getdents64\(\d+<([^>]*)>`)
	newTask  = regexp.MustCompile(`^(?:clone|clone3|fork|vfork)\(.* = (\d+)$`)
)

// traced runs cmd below strace and returns what it and the processes it
// starts asked about each path.
func traced(cmd *exec.Cmd, tmp string) (map[string]use, error) {
	dir, err := os.MkdirTemp(tmp, "strace-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	args := []string{"strace", "-ff", "-y", "-qq", "-s", "4096", "-e", "trace=%file,getdents64,clone,clone3,?fork,?vfork", "-o", filepath.Join(dir, "t")}
	cmd.Args = append(append(args, cmd.Path), cmd.Args[1:]...)
	if cmd.Path, err = exec.LookPath("strace"); err != nil {
		return nil, err
	}
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil {
		return nil, fmt.Errorf("strace: %w: %s", err, out)
	}
	// One file for each thread, so no call is cut in two by another thread's.
	names, err := fs.Glob(os.DirFS(dir), "t.*")
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("strace wrote nothing: %s", out)
	}
	p := parser{dir: dir, uses: map[string]use{}, started: map[string]bool{}}
	for _, name := range names {
		text, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		for _, m := range regexp.MustCompile(`(?m)`+newTask.String()).FindAllSubmatch(text, -1) {
			p.started[string(m[1])] = true
		}
	}
	for _, name := range names {
		if id := strings.TrimPrefix(filepath.Ext(name), "."); !p.started[id] {
			if err := p.parse(id, "", cmd.Dir); err != nil {
				return nil, err
			}
		}
	}
	return p.uses, nil
}

type parser struct {
	dir     string
	uses    map[string]use
	started map[string]bool // by another task of the trace
}

func (p *parser) add(path, program string, h how) {
	u := p.uses[path]
	if u.by == nil {
		u.by = map[string]bool{}
	}
	u.how |= h
	u.by[program] = true
	p.uses[path] = u
}

// parse reads the calls of a task that program started, and of those it starts.
func (p *parser) parse(id, program, cwd string) error {
	f, err := os.Open(filepath.Join(p.dir, "t."+id))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	lines := bufio.NewScanner(f)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		line := lines.Text()
		if m := newTask.FindStringSubmatch(line); m != nil {
			if err := p.parse(m[1], program, cwd); err != nil {
				return err
			}
			continue
		}
		if m := listCall.FindStringSubmatch(line); m != nil {
			p.add(m[1], program, listed)
			continue
		}
		m := atCall.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		path, err := strconv.Unquote(`"` + m[3] + `"`)
		if err != nil {
			return fmt.Errorf("%s: %w", line, err)
		}
		if m[2] != "" {
			cwd = m[2]
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(cwd, path)
		}
		path = filepath.Clean(path)
		_, result, _ := strings.CutLast(m[4], " = ")
		switch {
		case strings.HasPrefix(result, "-1 ENOENT"), strings.HasPrefix(result, "-1 ENOTDIR"):
			p.add(path, program, missing)
		case strings.HasPrefix(result, "-1"):
			p.add(path, program, looked)
		case m[1] == "execve":
			program = filepath.Base(path)
		case m[1] == "chdir":
			cwd = path
		case strings.HasPrefix(m[1], "open") && !strings.Contains(m[4], "O_WRONLY") && !strings.Contains(m[4], "O_CREAT") && !strings.Contains(m[4], "O_DIRECTORY"):
			p.add(path, program, read)
		case !strings.HasPrefix(m[1], "open"):
			p.add(path, program, looked)
		}
	}
	return lines.Err()
}

// below returns the uses of the paths in root, relative to it.
func below(root string, uses map[string]use) map[string]use {
	in := map[string]use{}
	for path, u := range uses {
		if rel, ok := strings.CutPrefix(path, root+"/"); ok {
			in[rel] = u
		}
	}
	return in
}

// outside sums up the paths that no mutation can reach by the directories in
// which they are, so that an input there does not go unnoticed.
func outside(root string, uses map[string]use) []string {
	count := map[string]int{}
	for path := range uses {
		if strings.HasPrefix(path, root+"/") || strings.HasPrefix(root, path) {
			continue
		}
		parts := strings.SplitN(path, "/", 5)
		count[strings.Join(parts[:min(len(parts), 4)], "/")]++
	}
	var out []string
	for _, dir := range slices.Sorted(maps.Keys(count)) {
		out = append(out, fmt.Sprintf("%s (%d)", dir, count[dir]))
	}
	return out
}
