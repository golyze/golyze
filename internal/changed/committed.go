package changed

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Committed returns, by name, the files that the commit checked out has directly in
// dir, a directory of the repository that module is in. The working tree does not
// matter: a file that is only there is left out, and one that was changed or deleted
// there is as it was committed. dir need not exist there.
func Committed(module, dir string) (map[string][]byte, error) {
	r, err := open(module, "golyze needs git to tell what is committed: %v", "only what is committed counts, and git finds no working tree here: %v")
	if err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(module)
	if err != nil {
		return nil, err
	}
	below, err := filepath.Rel(module, dir)
	if err != nil {
		return nil, err
	}
	in, ok := relTo(r.Root, filepath.Join(real, below))
	if !ok {
		return nil, fmt.Errorf("%s is outside the repository in %s", dir, r.Root)
	}
	head := r.commit("HEAD")
	if head == "" {
		return nil, nil // no commit yet
	}
	return r.filesIn(head, in)
}

// FilesAt returns the files that a directory of the repository, given by its absolute
// name, and those below it had at ref, by their names from there.
func (r *Repo) FilesAt(ref Reference, dir string) (map[string][]byte, error) {
	in, ok := r.Rel(dir)
	if !ok {
		in, ok = relTo(r.Root, dir) // it can be gone
	}
	if !ok {
		return nil, nil
	}
	return r.filesIn(ref.Commit, in, "-r")
}

// Differs reports whether a file, given by its absolute name, is not as it was at ref.
func (r *Repo) Differs(ref Reference, file string) bool {
	name, ok := r.Rel(file)
	if !ok {
		return false
	}
	before, err := r.git(call{}, "cat-file", "blob", ref.Commit+":"+name)
	if err != nil {
		return true // the change added it
	}
	now, err := os.ReadFile(file)
	// git can check out a file with other line ends.
	lines := func(data []byte) []byte { return bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")) }
	return err == nil && !bytes.Equal(lines(before), lines(now))
}

// Unmerged returns the files of a directory, given by its absolute name, and of those
// below it that git has in conflict, by their names from there.
func (r *Repo) Unmerged(dir string) ([]string, error) {
	in, ok := r.Rel(dir)
	if !ok {
		in, ok = relTo(r.Root, dir) // one side can have removed all of it
	}
	if !ok {
		return nil, nil
	}
	list, err := r.git(call{}, "ls-files", "-u", "-z", "--", ":(literal)"+in)
	if err != nil {
		return nil, err
	}
	var out []string
	for entry := range strings.SplitSeq(string(list), "\x00") {
		_, name, _ := strings.Cut(entry, "\t")
		if name, ok := strings.CutPrefix(name, in+"/"); ok && !slices.Contains(out, name) {
			out = append(out, name) // it is there for each side
		}
	}
	return out, nil
}

// filesIn returns the files that a commit has in a directory, or with -r also below.
func (r *Repo) filesIn(commit, in string, flags ...string) (map[string][]byte, error) {
	list, err := r.git(call{}, slices.Concat([]string{"ls-tree", "-z", "--full-tree"}, flags, []string{commit, "--", in + "/"})...)
	if err != nil {
		return nil, err
	}
	var names []string
	var ask strings.Builder
	for entry := range strings.SplitSeq(strings.TrimSuffix(string(list), "\x00"), "\x00") {
		about, name, ok := strings.Cut(entry, "\t")
		fields := strings.Fields(about)
		// A symbolic link is a blob too, and has another mode.
		if !ok || len(fields) != 3 || !strings.HasPrefix(fields[0], "100") {
			continue
		}
		names = append(names, strings.TrimPrefix(name, in+"/"))
		ask.WriteString(fields[2] + "\n")
	}
	if len(names) == 0 {
		return nil, nil
	}
	data, err := r.git(call{stdin: strings.NewReader(ask.String())}, "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for _, name := range names {
		// "<hash> blob <size>\n<content>\n"
		var hash, kind string
		var size int
		header, rest, _ := bytes.Cut(data, []byte("\n"))
		if n, _ := fmt.Sscan(string(header), &hash, &kind, &size); n != 3 || size < 0 || size >= len(rest) {
			return nil, fmt.Errorf("git cat-file: unexpected output %q for %s", header, name)
		}
		out[name], data = rest[:size], rest[size+1:]
	}
	return out, nil
}
