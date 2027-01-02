package load

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/golyze/golyze/internal/lazyregexp"
)

// CgoError is one reason why cgo wrote no Go files for a package.
type CgoError struct {
	// File is the base name of the package's file that it is about, or empty
	// when cgo names none. Column counts from 1, or is 0 when it is not known.
	File         string
	Line, Column int
	Msg          string
}

func (e CgoError) Error() string {
	switch {
	case e.File == "":
		return e.Msg
	case e.Column == 0:
		return fmt.Sprintf("%s:%d: %s", e.File, e.Line, e.Msg)
	}
	return fmt.Sprintf("%s:%d:%d: %s", e.File, e.Line, e.Column, e.Msg)
}

// CgoFailure returns the nearest package with CgoErrors among p and what it
// imports, directly or not, or nil.
func (p *Package) CgoFailure() *Package {
	return p.nearest(func(q *Package) bool { return len(q.Built().CgoErrors) > 0 })
}

// Dependency returns the package with the path among p and what it imports,
// directly or not, or nil.
func (p *Package) Dependency(path string) *Package {
	return p.nearest(func(q *Package) bool { return q.PkgPath == path })
}

func (p *Package) nearest(is func(*Package) bool) *Package {
	seen := map[*Package]bool{p: true}
	for queue := []*Package{p}; len(queue) > 0; queue = queue[1:] {
		if is(queue[0]) {
			return queue[0]
		}
		for _, d := range queue[0].Imports {
			if !seen[d] {
				seen[d] = true
				queue = append(queue, d)
			}
		}
	}
	return nil
}

var (
	// compilerLine is a message as cgo, gcc and clang write it.
	compilerLine = lazyregexp.New(`^(.+?):(\d+):(?:(\d+):)? (.+)$`)
	// includedFrom says which file includes the header that the next messages
	// are about. The first of several has the first words.
	includedFrom = lazyregexp.New(`^(?:In file included| +) from (.+?):(\d+)(?::\d+)?[:,]$`)
)

// fromCgo reports whether an error of the go command is the output of the cgo tool,
// the C compiler or the linker. Those begin with "# <package>", and that of
// pkg-config goes on with the command in brackets. A flag that the go command
// refuses is quoted later in the line.
func fromCgo(problem string) bool {
	_, output, ok := strings.Cut(problem, "\n")
	return ok && strings.HasPrefix(problem, "# ") && !strings.HasPrefix(output, "# [")
}

// rejection is what a finding says when the go command, or golyze in its place, did
// not get as far as cgo for p. text is what the go command said, or a
// pkgConfigError.
func rejection(p *Package, text string) string {
	var lines []string
	command := false // the output is that of pkg-config
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "# ["):
			command = true
		case line != "" && !strings.HasPrefix(line, "# "):
			lines = append(lines, line)
		}
	}
	said := strings.Join(lines, "; ")
	switch {
	case command:
		return "pkg-config: " + said
	case len(p.cgo.pkgConfig) > 0 && (strings.HasPrefix(said, "exit status ") || strings.HasPrefix(said, "exec: ")):
		// pkg-config printed nothing or did not run, and the go command names no
		// command then.
		return "pkg-config " + strings.Join(p.cgo.pkgConfig, " ") + ": " + said
	}
	return said
}

// cgoErrors reads what cgo or the go command, run in dir, said when it wrote
// nothing for p. A message about a header goes to the line of p that includes
// it. The result has at least one error.
func cgoErrors(p *Package, dir, problem string) []CgoError {
	source := func(name string) (string, bool) {
		i := slices.IndexFunc(p.Sources, func(src string) bool { return filepath.Base(src) == filepath.Base(name) })
		if i < 0 {
			return "", false
		}
		base := []string{""}
		if !filepath.IsAbs(name) {
			base = []string{dir, p.Dir}
		}
		return filepath.Base(name), slices.ContainsFunc(base, func(b string) bool {
			// Through a symbolic link, the same file has another path.
			full := filepath.Join(b, name)
			fi, err := os.Stat(full)
			src, srcErr := os.Stat(p.Sources[i])
			return full == p.Sources[i] || err == nil && srcErr == nil && os.SameFile(fi, src)
		})
	}
	var out []CgoError
	add := func(e CgoError) {
		e.Msg = strings.TrimPrefix(e.Msg, "cgo: ")
		if !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	var includer CgoError
	var rest []string
	for line := range strings.Lines(problem) {
		line = strings.TrimRight(line, "\r\n")
		// The go command puts "# <package>" before what a command prints.
		text, header := strings.CutPrefix(line, "# ")
		if text = strings.TrimSpace(text); text != "" && (!header || strings.Contains(text, " ")) {
			rest = append(rest, text)
		}
		if m := includedFrom.Get().FindStringSubmatch(line); m != nil {
			if name, ok := source(m[1]); ok {
				includer = CgoError{File: name}
				includer.Line, _ = strconv.Atoi(m[2])
			}
			continue
		}
		m := compilerLine.Get().FindStringSubmatch(line)
		if m == nil || strings.HasPrefix(m[4], "warning: ") || strings.HasPrefix(m[4], "note: ") {
			continue
		}
		e := CgoError{Msg: m[4]}
		if name, ok := source(m[1]); ok {
			e.File = name
			e.Line, _ = strconv.Atoi(m[2])
			e.Column, _ = strconv.Atoi(m[3])
		} else {
			e = includer
			e.Msg = line
		}
		add(e)
	}
	switch {
	case len(out) > 0:
	case len(rest) > 0:
		add(CgoError{Msg: strings.Join(rest, "; ")})
	default:
		add(CgoError{Msg: "the go command wrote no Go files for this package; an error in what the package imports can be the reason"})
	}
	return out
}
