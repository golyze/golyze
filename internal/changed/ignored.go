package changed

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Ignored is a file that git leaves out of a commit, and the pattern that says so.
type Ignored struct {
	Path string
	// Source is the file that has the pattern, and Line where.
	Source, Pattern string
	Line            int
}

// Ignored returns those of the files that git ignores. A file that git tracks
// already is none of them.
func (r *Repo) Ignored(paths []string) ([]Ignored, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	out, err := r.git(call{stdin: strings.NewReader(strings.Join(paths, "\x00") + "\x00")}, "check-ignore", "--verbose", "-z", "--stdin")
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 {
		return nil, nil // git ignores none
	}
	if err != nil {
		return nil, err
	}
	var found []Ignored
	fields := strings.Split(string(out), "\x00")
	for ; len(fields) > 4; fields = fields[4:] {
		source, pattern := filepath.FromSlash(fields[0]), fields[2]
		// It takes the file out of another pattern.
		if strings.HasPrefix(pattern, "!") {
			continue
		}
		line, err := strconv.Atoi(fields[1])
		if err != nil {
			return nil, err
		}
		if !filepath.IsAbs(source) {
			source = filepath.Join(r.Root, source)
		}
		found = append(found, Ignored{Path: fields[3], Source: source, Pattern: pattern, Line: line})
	}
	return found, nil
}
