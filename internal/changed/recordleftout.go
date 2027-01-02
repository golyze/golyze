package changed

import (
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
)

// RecordLeftOut returns the files of the record of a module that git tracks and the
// working tree does not have, as in a sparse checkout, by their absolute names, and the
// directory that git would have to check out, relative to the working tree's top.
func (r *Repo) RecordLeftOut(module string) (files []string, dir string, err error) {
	// Rel resolves the links above a name, and the record's directory can be gone.
	goMod, ok := r.Rel(filepath.Join(module, "go.mod"))
	if !ok {
		return nil, "", nil
	}
	in, err := filepath.Rel(module, baseline.Path(module))
	if err != nil {
		return nil, "", err
	}
	record := path.Join(path.Dir(goMod), filepath.ToSlash(in))
	list, err := r.git(call{}, "ls-files", "-t", "-z", "--", ":(literal)"+record)
	if err != nil {
		return nil, "", err
	}
	for entry := range strings.SplitSeq(string(list), "\x00") {
		name, ok := strings.CutPrefix(entry, "S ")
		if !ok {
			continue
		}
		if _, err := os.Lstat(r.path(name)); err != nil {
			files = append(files, filepath.Join(baseline.Path(module), filepath.FromSlash(strings.TrimPrefix(name, record+"/"))))
		}
	}
	return files, path.Dir(record), nil
}

// MayLeaveOut reports whether the working tree that dir is in was ever a sparse checkout.
// It asks no git, which takes longer than a run without changes.
func MayLeaveOut(dir string) bool {
	for {
		git := filepath.Join(dir, ".git")
		if _, err := os.Stat(git); err == nil {
			// In a linked working tree or a submodule, .git is a file that names the directory.
			if data, err := os.ReadFile(git); err == nil {
				git = strings.TrimSpace(strings.TrimPrefix(string(data), "gitdir:"))
				if !filepath.IsAbs(git) {
					git = filepath.Join(dir, git)
				}
			}
			_, err := os.Stat(filepath.Join(git, "info", "sparse-checkout"))
			return err == nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// LeftOutNaming returns the files that the working tree leaves out, as in a sparse
// checkout, and that a rename of a rule would have to change, relative to the working
// tree's top: those that have its ID, and its file in a record, which has it in the name.
func (r *Repo) LeftOutNaming(id string) ([]string, error) {
	named, err := r.ask("grep", "--cached", "-l", "-z", "--full-name", "-F", "-e", id, "--", ":/")
	if err != nil {
		return nil, err
	}
	with := map[string]bool{}
	for name := range strings.SplitSeq(named, "\x00") {
		with[name] = true
	}
	list, err := r.git(call{}, "ls-files", "-t", "-z", "--full-name", "--", ":/")
	if err != nil {
		return nil, err
	}
	record := "/" + filepath.ToSlash(filepath.Join(baseline.Path(""), filepath.FromSlash(id)+".yaml"))
	var out []string
	for entry := range strings.SplitSeq(string(list), "\x00") {
		name, ok := strings.CutPrefix(entry, "S ")
		if !ok || !with[name] && !strings.HasSuffix("/"+name, record) {
			continue
		}
		if _, err := os.Lstat(r.path(name)); err != nil {
			out = append(out, name)
		}
	}
	return out, nil
}
