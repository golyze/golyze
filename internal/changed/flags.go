package changed

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// goEnvFlags returns the flags in GOFLAGS, which can also come from go env -w.
func goEnvFlags(dir string) ([]string, error) {
	flags := os.Getenv("GOFLAGS")
	cmd := exec.Command("go", "env", "GOFLAGS")
	cmd.Dir = dir
	if out, err := cmd.Output(); err == nil {
		flags = strings.TrimSpace(string(out))
	}
	out, err := splitQuoted(flags)
	if err != nil {
		return nil, fmt.Errorf("GOFLAGS: %w", err)
	}
	return out, nil
}

// goFlag returns the name and the value of a flag in GOFLAGS.
func goFlag(f string) (name, value string) {
	name, value, _ = strings.Cut(strings.TrimPrefix(strings.TrimPrefix(f, "-"), "-"), "=")
	return name, value
}

// modFlag returns the value of the last -modfile, which is the one that counts.
func modFlag(flags []string) string {
	last := ""
	for _, f := range flags {
		if name, value := goFlag(f); name == "modfile" {
			last = value
		}
	}
	return last
}

// goFlags returns GOFLAGS for the tree: -modfile names its file, -mod=vendor
// goes with the vendor directory, and a program that -toolexec names in the
// repository stays that of the working tree. The tree has no .git, which in
// the working tree keeps go from trusting an .hg that git tracks, and hg from
// running the hooks in it.
func (t *Tree) goFlags() []string {
	var out []string
	for _, f := range t.flags {
		switch name, value := goFlag(f); {
		case name == "modfile":
			at := local(filepath.Join(t.dir, "go.mod"), value)
			if f = "-modfile=" + t.Path(at); !t.hasDir(filepath.Dir(at)) {
				// It would lead out of the tree. The go command says that
				// there is no such file.
				f = "-modfile=" + filepath.Join(t.root, "missing", filepath.Base(at))
			}
		case name == "toolexec":
			f = "-toolexec=" + absoluteProgram(t.ran, value)
		case name == "buildvcs" || name == "mod" && value == "vendor" && !t.vendored():
			continue
		}
		out = append(out, f)
	}
	return append(out, "-buildvcs=false")
}

// absoluteProgram returns a command line whose program does not depend on the
// directory it is run in, which was dir.
func absoluteProgram(dir, command string) string {
	args, err := splitQuoted(command)
	if err != nil || len(args) == 0 || filepath.IsAbs(args[0]) || !strings.ContainsAny(args[0], `/`+string(filepath.Separator)) {
		return command
	}
	args[0] = filepath.Join(dir, args[0])
	joined, err := joinQuoted(args)
	if err != nil {
		return command
	}
	return joined
}

// splitQuoted splits a list as the go command does in its settings: a field
// can be in single or double quotes, in which nothing is special.
func splitQuoted(s string) ([]string, error) {
	const space = " \t\r\n"
	var out []string
	for s = strings.TrimLeft(s, space); s != ""; s = strings.TrimLeft(s, space) {
		if q := s[0]; q == '\'' || q == '"' {
			field, rest, ok := strings.Cut(s[1:], string(q))
			if !ok {
				return nil, fmt.Errorf("unterminated %c in %s", q, s)
			}
			out, s = append(out, field), rest
			continue
		}
		end := strings.IndexAny(s, space)
		if end < 0 {
			end = len(s)
		}
		out, s = append(out, s[:end]), s[end:]
	}
	return out, nil
}

// joinQuoted is the reverse of splitQuoted.
func joinQuoted(fields []string) (string, error) {
	out := make([]string, len(fields))
	for i, f := range fields {
		switch {
		case f != "" && !strings.ContainsAny(f, " \t\r\n") && f[0] != '\'' && f[0] != '"':
			out[i] = f
		case !strings.Contains(f, "'"):
			out[i] = "'" + f + "'"
		case !strings.Contains(f, `"`):
			out[i] = `"` + f + `"`
		default:
			return "", fmt.Errorf("%s has both kinds of quotes", f)
		}
	}
	return strings.Join(out, " "), nil
}
