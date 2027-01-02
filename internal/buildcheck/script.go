package main

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/txtar"
)

// script runs one of the scripts that test cmd/go. It carries out the commands
// that change files or the environment, and compares golyze with the go command
// wherever the script has the go command read packages. What the script expects does
// not matter.
type script struct {
	t    *tools
	name string
	work string
	dir  string
	env  map[string]string
	seen map[[32]byte]bool
	line int
	out  []difference
}

func runScript(t *tools, root, name string) []difference {
	failed := func(err error) []difference {
		return []difference{{class: fails, name: name, golyzeSays: "buildcheck: " + err.Error()}}
	}
	ar, err := txtar.ParseFile(filepath.Join(root, name))
	if err != nil {
		return failed(err)
	}
	work, err := os.MkdirTemp(t.work, "script-*") //golyze:ignore local/tempdir it is in the one that run removes
	if err != nil {
		return failed(err)
	}
	defer remove(work)

	s := &script{t: t, name: name, work: work, seen: map[[32]byte]bool{}, env: map[string]string{
		"WORK": work, "GOPATH": filepath.Join(work, "gopath"), "TMPDIR": filepath.Join(work, "tmp"),
		"GOOS": runtime.GOOS, "GOARCH": runtime.GOARCH, "GOROOT": filepath.Dir(filepath.Dir(t.goCmd)),
		"PATH": os.Getenv("PATH"), "devnull": os.DevNull, "goversion": goVersion(),
		"/": "/", ":": ":", "newline": "\n",
	}}
	s.dir = filepath.Join(work, "gopath", "src")
	for _, d := range []string{s.dir, s.env["TMPDIR"]} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return failed(err)
		}
	}
	for _, f := range ar.Files {
		s.write(s.path(s.expand(f.Name)), f.Data)
	}
	for line := range strings.Lines(string(ar.Comment)) {
		s.line++
		if !s.do(strings.TrimRight(line, "\n")) {
			break
		}
	}
	if len(s.seen) == 0 {
		s.compare(nil)
	}
	return s.out
}

// remove deletes a directory of this run, also below one without permissions, as
// those of the module cache are.
func remove(dir string) {
	_ = exec.Command("chmod", "-R", "u+rwX", dir).Run()
	_ = os.RemoveAll(dir)
}

func (s *script) path(name string) string {
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	return filepath.Join(s.dir, name)
}

// mine reports whether a path is below the directory of the script, the only
// place that it may change.
func (s *script) mine(path string) bool { return strings.HasPrefix(path, s.work+"/") }

func (s *script) write(to string, data []byte) {
	if s.mine(to) {
		_ = os.MkdirAll(filepath.Dir(to), 0o755)
		_ = os.WriteFile(to, data, 0o644)
	}
}

func (s *script) expand(text string) string {
	return os.Expand(text, func(name string) string { return s.env[name] })
}

// words splits a line as cmd/internal/script does.
func (s *script) words(line string) []string {
	var out []string
	var word, raw strings.Builder
	in, quoted := false, false
	flush := func() { word.WriteString(s.expand(raw.String())); raw.Reset() }
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quoted && c == '\'' && i+1 < len(line) && line[i+1] == '\'':
			word.WriteByte('\'')
			i++
		case c == '\'':
			flush()
			quoted, in = !quoted, true
		case quoted:
			word.WriteByte(c)
		case c == ' ' || c == '\t' || c == '\r' || c == '#' && !in:
			if in {
				flush()
				out = append(out, word.String())
				word.Reset()
				in = false
			}
			if c == '#' {
				return out
			}
		default:
			raw.WriteByte(c)
			in = true
		}
	}
	if in {
		flush()
		out = append(out, word.String())
	}
	return out
}

// do carries out one line. It returns false when the script ends there.
func (s *script) do(line string) bool {
	w := s.words(line)
	for len(w) > 0 && (w[0] == "!" || w[0] == "?" || strings.HasPrefix(w[0], "[")) {
		if strings.HasPrefix(w[0], "[") {
			name, not := strings.CutPrefix(strings.Trim(w[0], "[]"), "!")
			if s.holds(name) == not {
				return true
			}
		}
		w = w[1:]
	}
	if len(w) > 0 && w[len(w)-1] == "&" {
		w = w[:len(w)-1]
	}
	if len(w) == 0 {
		return true
	}
	args := w[1:]
	switch w[0] {
	case "skip", "stop":
		return false
	case "env":
		for _, a := range args {
			if k, v, ok := strings.Cut(a, "="); ok {
				s.env[k] = v
			}
		}
	case "cd":
		if len(args) == 1 {
			s.dir = s.path(args[0])
		}
	case "mkdir":
		for _, a := range args {
			if p := s.path(a); s.mine(p) {
				_ = os.MkdirAll(p, 0o755)
			}
		}
	case "rm":
		for _, a := range args {
			if p := s.path(a); s.mine(p) {
				remove(p)
			}
		}
	case "cp":
		if len(args) < 2 {
			return true
		}
		to := s.path(args[len(args)-1])
		fi, err := os.Stat(to)
		for _, a := range args[:len(args)-1] {
			target := to
			if err == nil && fi.IsDir() {
				target = filepath.Join(to, filepath.Base(a))
			}
			if data, err := os.ReadFile(s.path(a)); err == nil {
				s.write(target, data)
			}
		}
	case "mv":
		if len(args) == 2 && s.mine(s.path(args[0])) && s.mine(s.path(args[1])) {
			_ = os.Rename(s.path(args[0]), s.path(args[1]))
		}
	case "symlink":
		if len(args) == 3 && s.mine(s.path(args[0])) {
			_ = os.Symlink(args[2], s.path(args[0]))
		}
	case "chmod":
		if len(args) < 2 {
			return true
		}
		mode, err := strconv.ParseUint(args[0], 0, 32)
		for _, a := range args[1:] {
			if p := s.path(a); err == nil && s.mine(p) {
				_ = os.Chmod(p, fs.FileMode(mode))
			}
		}
	case "replace":
		if len(args) < 3 || len(args)%2 == 0 {
			return true
		}
		var pairs []string
		for _, a := range args[:len(args)-1] {
			if u, err := strconv.Unquote(`"` + a + `"`); err == nil {
				a = u
			}
			pairs = append(pairs, a)
		}
		to := s.path(args[len(args)-1])
		if data, err := os.ReadFile(to); err == nil {
			s.write(to, []byte(strings.NewReplacer(pairs...).Replace(string(data))))
		}
	case "go":
		if len(args) > 0 {
			s.goCommand(args)
		}
	}
	return true
}

func (s *script) holds(cond string) bool {
	kind, arg, _ := strings.Cut(cond, ":")
	switch kind {
	case "GOOS":
		return arg == runtime.GOOS
	case "GOARCH":
		return arg == runtime.GOARCH
	case "compiler":
		return arg == "gc"
	case "exec":
		_, err := exec.LookPath(arg)
		return err == nil
	case "cgo", "symlink", "git", "link", "race", "fuzz", "fuzz-instrumented", "buildmode":
		return true
	case "cross":
		return s.env["GOOS"] != runtime.GOOS || s.env["GOARCH"] != runtime.GOARCH
	case "case-sensitive":
		_, err := os.Stat(strings.ToUpper(s.work))
		return err != nil
	}
	return false
}

// environ is the environment of the script, without what only the script knows and
// what would leave this machine.
func (s *script) environ() []string {
	var out []string
	for k, v := range s.env {
		switch {
		case slices.Contains([]string{"/", ":", "devnull", "goversion", "newline", "GOROOT", "GOCACHE", "WORK", "HOME", "GOTOOLCHAIN", "GOENV", "TMPDIR", "GOTMPDIR"}, k):
		case strings.HasPrefix(k, "TESTGO"):
		case k == "GOPROXY" && !strings.HasPrefix(v, "file:"):
		case k == "PATH":
			out = append(out, k+"="+filepath.Dir(s.t.goCmd)+string(filepath.ListSeparator)+v)
		default:
			out = append(out, k+"="+v)
		}
	}
	slices.Sort(out)
	return out
}

// buildFlags are the flags that decide what a build reads. GOFLAGS hands them to
// golyze.
var buildFlags = regexp.MustCompile(`^--?(tags|mod|modfile|overlay|race|msan|asan|trimpath|pgo)(=.*)?$`)

func (s *script) goCommand(args []string) {
	dir, flags := s.dir, s.env["GOFLAGS"]
	defer func() { s.dir, s.env["GOFLAGS"] = dir, flags }()
	if c, ok := strings.CutPrefix(args[0], "-C="); ok {
		s.dir, args = s.path(c), args[1:]
	} else if args[0] == "-C" && len(args) > 2 {
		s.dir, args = s.path(args[1]), args[2:]
	}
	if len(args) == 0 {
		return
	}
	switch args[0] {
	case "mod", "work", "get":
		_, _, _, _ = s.t.run(s.dir, s.environ(), s.t.goCmd, args...)
		return
	case "build", "vet", "test", "list", "run", "install":
	default:
		return
	}
	var targets []string
	for i := 1; i < len(args); i++ {
		a := args[i]
		m := buildFlags.FindStringSubmatch(a)
		switch {
		case a == "-m":
			return // about modules
		case m != nil:
			if m[2] == "" && !slices.Contains([]string{"race", "msan", "asan", "trimpath"}, m[1]) && i+1 < len(args) {
				i++
				a += "=" + args[i]
			}
			if !strings.ContainsAny(a, " \t") {
				s.env["GOFLAGS"] = strings.TrimSpace(s.env["GOFLAGS"] + " " + a)
			}
		case strings.HasPrefix(a, "-") || strings.HasSuffix(a, ".go"):
		case strings.HasPrefix(a, ".") || filepath.IsAbs(a) && s.mine(a):
			targets = append(targets, a)
		}
	}
	s.compare(targets)
}

// compare compares the targets, and the whole module.
func (s *script) compare(targets []string) {
	if s.env["GO111MODULE"] == "off" || !s.inModule() {
		s.compareAsWorkspace()
		return
	}
	all := []string{"./..."}
	s.compareIn(s.dir, all)
	if len(targets) > 0 && !slices.Equal(targets, all) {
		s.compareIn(s.dir, targets)
	}
}

func (s *script) inModule() bool {
	for d := s.dir; s.mine(d); d = filepath.Dir(d) {
		for _, name := range []string{"go.mod", "go.work"} {
			if _, err := os.Stat(filepath.Join(d, name)); err == nil {
				return true
			}
		}
	}
	return false
}

func (s *script) compareIn(dir string, targets []string) {
	env := s.environ()
	if _, err := os.Stat(dir); err != nil || !s.isNew(dir, env, targets) {
		return
	}
	name := fmt.Sprintf("%s:%d", s.name, s.line)
	if at, err := filepath.Rel(filepath.Join(s.work, "gopath", "src"), dir); err == nil && at != "." {
		name += " in " + filepath.ToSlash(at)
	}
	if targets[0] != "./..." {
		name += ": " + strings.ReplaceAll(strings.Join(targets, " "), s.work, "$WORK")
	}
	s.out = append(s.out, s.t.compare(name, dir, env, targets)...)
}

// isNew reports whether nothing that a comparison depends on was there before.
func (s *script) isNew(dir string, env, targets []string) bool {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%q %q %q\n", dir, env, targets)
	_ = filepath.WalkDir(s.work, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		_, _ = fmt.Fprintf(h, "%q %v\n", path, fi.Mode())
		switch d.Type() {
		case 0:
			data, _ := os.ReadFile(path)
			_, _ = h.Write(data)
		case fs.ModeSymlink:
			to, _ := os.Readlink(path)
			_, _ = fmt.Fprintf(h, "%q\n", to)
		}
		return nil
	})
	key := [32]byte(h.Sum(nil))
	if s.seen[key] {
		return false
	}
	s.seen[key] = true
	return true
}

// compareAsWorkspace compares the packages of a script for GOPATH mode, which
// golyze does not have, or of one without a go.mod. In a copy, each directory of
// $GOPATH/src becomes a module of a workspace, which keeps the import paths.
func (s *script) compareAsWorkspace() {
	src := filepath.Join(s.work, "gopath", "src")
	env := slices.DeleteFunc(s.environ(), func(e string) bool {
		return strings.HasPrefix(e, "GO111MODULE=") || strings.HasPrefix(e, "GOPATH=")
	})
	entries, err := os.ReadDir(src)
	if err != nil || !s.isNew(src, env, nil) {
		return
	}
	to, err := os.MkdirTemp(s.t.work, "workspace-*") //golyze:ignore local/tempdir it is in the one that run removes
	if err != nil {
		return
	}
	defer remove(to)
	if err := os.CopyFS(to, os.DirFS(src)); err != nil {
		return
	}
	goWork, targets := "go "+goVersion()+"\n", []string{}
	use := func(name, module, target string) {
		mod := filepath.Join(to, name, "go.mod")
		if _, err := os.Stat(mod); err != nil {
			_ = os.WriteFile(mod, []byte("module "+module+"\n\ngo "+goVersion()+"\n"), 0o644)
		}
		goWork += "use ./" + name + "\n"
		targets = append(targets, target)
	}
	loose := false // Go files in $GOPATH/src itself
	for _, e := range entries {
		switch {
		case !e.IsDir():
			loose = loose || strings.HasSuffix(e.Name(), ".go")
		case e.Name() != "vendor" && hasFile(filepath.Join(to, e.Name()), ".go"):
			use(e.Name(), e.Name(), "./"+e.Name()+"/...")
		}
	}
	if loose {
		use("", "example.com/root", ".")
	}
	if len(targets) == 0 || os.WriteFile(filepath.Join(to, "go.work"), []byte(goWork), 0o644) != nil {
		return
	}
	s.out = append(s.out, s.t.compare(fmt.Sprintf("%s:%d as a workspace", s.name, s.line), to, env, targets)...)
}
