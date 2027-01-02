package changed

import (
	"errors"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Ignored is a file that git leaves out of a commit, and why.
type Ignored struct {
	Path string
	// Source is the file that has the pattern that says so, and Line where.
	Source, Pattern string
	Line            int
	// Repository is the directory of another git repository that has the file, which
	// this one does not have as a submodule. The rest is empty then.
	Repository string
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

// Named returns the files that git tracks or would add and whose names match a glob, such
// as *.go.
func (r *Repo) Named(name string) ([]string, error) {
	out, err := r.git(call{}, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", ":(glob)**/"+name)
	if err != nil {
		return nil, err
	}
	var files []string
	for name := range strings.SplitSeq(string(out), "\x00") {
		if name != "" {
			files = append(files, r.path(name))
		}
	}
	return files, nil
}

// Ignored returns those of the files of the working tree that git ignores and that
// the tree therefore has as they are now, with the paths as they were given. Those in
// another repository that is no submodule are among them, since git leaves them out too.
func (t *Tree) Ignored(files []string) ([]Ignored, error) {
	copied := map[string]bool{}
	for _, extra := range t.state.Extra {
		copied[extra.From] = true
	}
	given := map[string]string{} // by the name in the repository
	for _, f := range files {
		if name, ok := t.repo.Rel(f); ok && copied[name] {
			given[name] = f
		}
	}
	asked := map[string]string{}
	var paths []string
	for chunk := range slices.Chunk(slices.Sorted(maps.Keys(given)), 500) {
		// Repo.Ignored fails on a file of a submodule, which the tree has too.
		out, err := t.repo.git(call{}, append([]string{"--literal-pathspecs", "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--"}, chunk...)...)
		if err != nil {
			return nil, err
		}
		names := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
		for _, name := range chunk {
			// git names only the directory of another repository.
			if slices.ContainsFunc(names, func(n string) bool { return n == name || strings.HasSuffix(n, "/") && strings.HasPrefix(name, n) }) {
				paths = append(paths, t.repo.path(name))
				asked[t.repo.path(name)] = given[name]
				delete(given, name)
			}
		}
	}
	found, err := t.repo.Ignored(paths)
	for i := range found {
		found[i].Path = asked[found[i].Path]
	}
	if err != nil || len(given) == 0 {
		return found, err
	}
	// Asked for a file in another repository, git names nothing.
	out, err := t.repo.git(call{}, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	var others []string
	for name := range strings.SplitSeq(string(out), "\x00") {
		if strings.HasSuffix(name, "/") {
			others = append(others, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(given)) {
		for _, other := range others {
			if strings.HasPrefix(name, other) {
				found = append(found, Ignored{Path: given[name], Repository: t.repo.path(other)})
			}
		}
	}
	return found, nil
}
