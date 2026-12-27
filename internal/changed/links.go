package changed

import (
	"bytes"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// linkedFile is a Go file that is a symbolic link to a file of the repository.
type linkedFile struct {
	name        string
	before, now []byte
}

// linkedFiles returns the Go files that are the same symbolic links at ref and in the
// working tree, and lead to a file of the repository with another content now. A diff
// of the Go files does not have them.
func (r *Repo) linkedFiles(ref Reference, d *Diff) ([]linkedFile, error) {
	out, err := r.git(call{}, append([]string{"ls-files", "--stage", "-z", "--"}, goFiles...)...)
	if err != nil {
		return nil, err
	}
	var found []linkedFile
	var targets []string
	for entry := range strings.SplitSeq(string(out), "\x00") {
		mode, rest, _ := strings.Cut(entry, " ")
		_, name, ok := strings.Cut(rest, "\t")
		if !ok || mode != "120000" || path.Ext(name) != ".go" || d.files[name] != nil {
			continue
		}
		real, err := filepath.EvalSymlinks(r.path(name))
		if err != nil {
			continue
		}
		target, ok := r.Rel(real)
		if !ok || !r.Has(ref, target) {
			continue
		}
		data, err := os.ReadFile(real)
		if err != nil {
			continue
		}
		found, targets = append(found, linkedFile{name: name, now: data}), append(targets, target)
	}
	if len(found) == 0 {
		return nil, nil
	}
	contents, err := r.contents(ref, targets)
	if err != nil {
		return nil, err
	}
	var changed []linkedFile
	for i, f := range found {
		if f.before = contents[i]; !bytes.Equal(f.before, f.now) {
			changed = append(changed, f)
		}
	}
	return changed, nil
}
