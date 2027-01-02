package changed

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Committed returns the top of the repository that dir is in and, by their absolute
// names, the files of the commit checked out that want takes. The working tree does not
// matter: a file that is only there is left out, and one that was changed or deleted
// there is as it was committed.
func Committed(dir string, want func(file string) bool) (top string, files map[string][]byte, err error) {
	r, err := open(dir, "golyze needs git to tell what is committed: %v", "only what is committed counts, and git finds no working tree here: %v")
	if err != nil {
		return "", nil, err
	}
	head, err := r.commit("HEAD")
	if err != nil {
		return "", nil, err
	}
	if head == "" {
		return r.Root, nil, nil // no commit yet
	}
	at := func(name string) string { return filepath.Join(r.Root, filepath.FromSlash(name)) }
	found, err := r.filesOf(func(name string) bool { return want(at(name)) }, "-r", head)
	if err != nil {
		return "", nil, err
	}
	files = map[string][]byte{}
	for name, data := range found {
		files[at(name)] = data
	}
	return r.Root, files, nil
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
	found, err := r.filesOf(func(string) bool { return true }, "-r", ref.Commit, "--", in+"/")
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for name, data := range found {
		files[strings.TrimPrefix(name, in+"/")] = data
	}
	return files, nil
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

// filesOf returns the files that want takes of those that git ls-tree lists, by their
// names from the top.
func (r *Repo) filesOf(want func(name string) bool, args ...string) (map[string][]byte, error) {
	list, err := r.git(call{}, append([]string{"ls-tree", "-z", "--full-tree"}, args...)...)
	if err != nil {
		return nil, err
	}
	var names []string
	var ask strings.Builder
	for entry := range strings.SplitSeq(strings.TrimSuffix(string(list), "\x00"), "\x00") {
		about, name, ok := strings.Cut(entry, "\t")
		fields := strings.Fields(about)
		// A symbolic link is a blob too, and has another mode.
		if !ok || len(fields) != 3 || !strings.HasPrefix(fields[0], "100") || !want(name) {
			continue
		}
		names = append(names, name)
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
