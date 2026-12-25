package changed

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/config"
)

// Configs is a copy of what decided at a reference what golyze checks: the
// golyze.yaml files with those that they extend, the go.mod files, and the rules of
// the repository.
type Configs struct {
	Dir  string // stands for the root of the repository
	tmp  string // has Dir so far below that a path up from there stays in it
	repo *Repo
}

var configFiles = []string{":(top,glob)**/" + config.FileName, ":(top,glob)**/go.mod", ":(top,glob)**/" + rulesDir + "/**"}

// ConfigsAt returns the configurations at ref, or nil when the change touched none.
// more are other files and directories, absolute, that the ones now depend on.
func (r *Repo) ConfigsAt(ref Reference, more []string) (*Configs, error) {
	specs := slices.Clone(configFiles)
	for _, file := range more {
		if name, ok := r.Rel(file); ok && name != "." {
			specs = append(specs, ":(top,literal)"+name)
		}
	}
	touched, err := r.git(call{}, append([]string{"diff-index", "--name-only", "-z", "--no-renames", "--no-relative", "--ignore-submodules=all", ref.Commit, "--"}, specs...)...)
	if err != nil {
		return nil, err
	}
	if len(touched) == 0 {
		if touched, err = r.git(call{}, append([]string{"ls-files", "-z", "--others", "--exclude-standard", "--"}, specs...)...); err != nil || len(touched) == 0 {
			return nil, err
		}
	}
	dir, err := os.MkdirTemp("", "golyze-configs-")
	if err != nil {
		return nil, err
	}
	c := &Configs{tmp: dir, repo: r}
	if c.tmp, err = filepath.EvalSymlinks(dir); err == nil {
		c.Dir = filepath.Join(c.tmp, strings.Repeat("r"+string(filepath.Separator), 30))
		if err = os.MkdirAll(c.Dir, 0o755); err == nil {
			err = c.checkOut(ref)
		}
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// Close removes the copy.
func (c *Configs) Close() { _ = os.RemoveAll(c.tmp) }

// Path returns the name that a file of the repository, given by its absolute name,
// has in the copy. Another file keeps its name.
func (c *Configs) Path(file string) string {
	if name, ok := c.repo.Rel(file); ok {
		return filepath.Join(c.Dir, filepath.FromSlash(name))
	}
	return file
}

// Original returns the text with the names that the files have in the repository.
func (c *Configs) Original(text string) string { return strings.ReplaceAll(text, c.Dir, c.repo.Root) }

// At tells where to read a file that a configuration of the copy names.
func (c *Configs) At(file string) string {
	if _, ok := relTo(c.Dir, file); ok {
		return file
	}
	if _, ok := relTo(c.tmp, file); ok { // above the root of the repository
		rel, _ := filepath.Rel(c.Dir, file)
		return filepath.Join(c.repo.Root, rel)
	}
	return c.Path(file)
}

func (c *Configs) checkOut(ref Reference) error {
	index, remove, err := c.repo.ownIndex()
	if err != nil {
		return err
	}
	defer remove()
	if _, err := c.repo.git(index, "read-tree", "--reset", ref.Commit); err != nil {
		return err
	}
	out, err := c.repo.git(index, "ls-files", "-z", "--cached", "--full-name")
	if err != nil {
		return err
	}
	all := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	there := make(map[string]bool, len(all))
	var next []string
	for _, name := range all {
		there[name] = true
		if base := path.Base(name); base == config.FileName || base == "go.mod" || rulesOf(name) != "" {
			next = append(next, name)
		}
	}
	done := map[string]bool{}
	for len(next) > 0 {
		if _, err := c.repo.git(call{env: append(index.env, "GIT_LFS_SKIP_SMUDGE=1"), stdin: strings.NewReader(strings.Join(next, "\x00") + "\x00")},
			"checkout-index", "-z", "--stdin", "--force", "--prefix="+filepath.ToSlash(c.Dir)+"/"); err != nil {
			return err
		}
		read := next
		next = nil
		for _, name := range read {
			done[name] = true
		}
		for _, name := range read {
			for _, needed := range c.needs(name) {
				names := []string{needed}
				if !there[needed] {
					names = slices.DeleteFunc(slices.Clone(all), func(n string) bool { return !strings.HasPrefix(n, needed+"/") })
				}
				for _, n := range names {
					if there[n] && !done[n] {
						done[n] = true
						next = append(next, n)
					}
				}
			}
		}
	}
	return nil
}

// needs lists the files and directories that one of the copy names, relative to the
// root of the repository.
func (c *Configs) needs(name string) []string {
	file := filepath.Join(c.Dir, filepath.FromSlash(name))
	info, err := os.Lstat(file)
	if err != nil {
		return nil
	}
	var out []string
	add := func(to string) {
		if to = filepath.ToSlash(to); !path.IsAbs(to) {
			to = path.Join(path.Dir(name), to)
		} else if rel, ok := c.repo.Rel(to); ok {
			to = rel
		}
		// The directory around needs no more than its go.mod, which is there.
		if fs.ValidPath(to) && to != "." && !strings.HasPrefix(name, to+"/") {
			out = append(out, to)
		}
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		if to, err := os.Readlink(file); err == nil {
			add(to)
		}
		return out
	}
	switch data, err := os.ReadFile(file); {
	case err != nil:
	case path.Base(name) == "go.mod":
		if rulesOf(name) == "" {
			break
		}
		for _, dir := range Replaced(data) {
			add(dir)
		}
	case strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml"):
		for _, e := range config.Extends(data) {
			if !strings.HasPrefix(e, "golyze:") {
				add(e)
			}
		}
	}
	return out
}

// Replaced lists the directories that a go.mod replaces modules with, as written.
func Replaced(data []byte) []string {
	f, err := modfile.ParseLax("go.mod", data, nil)
	if err != nil {
		return nil
	}
	var out []string
	for _, r := range f.Replace {
		if r.New.Version == "" {
			out = append(out, r.New.Path)
		}
	}
	return out
}
