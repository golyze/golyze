package changed

import (
	"bytes"
	"fmt"
	"path"
	"path/filepath"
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
	list, err := r.git(call{}, "ls-tree", "-z", "--full-tree", head, "--", in+"/")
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
		names = append(names, path.Base(name))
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
