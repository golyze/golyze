package changed

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/tempdir"
)

// Configs is a copy of what decided at a reference what golyze checks: the
// .golyze.yaml files with those that they extend, the go.mod files, and the rules of
// the repository.
type Configs struct {
	Dir    string // stands for the root of the repository
	remove func()
	tmp    string // has Dir so far below that a path up from there stays in it
	repo   *Repo
}

// Depends names, by absolute paths, what the configurations now depend on beside
// the files that ConfigsAt knows by name. Symbolic links on the way to any of
// them count, and so do the files that they lead to.
type Depends struct {
	// Trees are files, and directories with all that is in them.
	Trees []string
	// Dirs are directories of which only the files directly in them count.
	Dirs []string
	// Files are the files that are read. Trees or Dirs have them, so that only
	// the links to them count, and those that git ignores, which the copy gets
	// as they are now.
	Files []string
	// Embeds are patterns of go:embed.
	Embeds []Embed
	// Links are paths of which only the links to them count, as a directory
	// whose go.mod alone is read.
	Links []string
}

// Embed is a pattern of go:embed and the directory of its package.
type Embed struct{ Dir, Pattern string }

// dependencies is Depends by names in the repository.
type dependencies struct {
	trees, dirs, globs []string
	files              []string // with links resolved, and absolute
}

func (r *Repo) dependencies(d Depends) dependencies {
	var out dependencies
	add := func(to *[]string, file string) {
		if name, ok := r.Rel(file); ok {
			*to = append(*to, name)
		}
	}
	resolve := func(file string) (string, bool) {
		links, target := followLinks(file)
		for _, link := range links {
			add(&out.trees, link)
		}
		return target, len(links) > 0
	}
	for _, file := range d.Trees {
		to, _ := resolve(file)
		add(&out.trees, file)
		add(&out.trees, to)
	}
	for _, dir := range d.Dirs {
		to, _ := resolve(dir)
		add(&out.dirs, to)
	}
	for _, file := range d.Files {
		to, linked := resolve(file)
		if linked {
			add(&out.trees, to)
		}
		out.files = append(out.files, to)
	}
	for _, path := range d.Links {
		resolve(path)
	}
	for _, e := range d.Embeds {
		to, _ := resolve(e.Dir)
		if name, ok := r.Rel(to); ok {
			out.globs = append(out.globs, path.Join(globEscaper.Replace(name), e.Pattern))
		}
	}
	// The root of the repository has no name that a tree could have.
	out.trees = slices.DeleteFunc(out.trees, func(name string) bool { return name == "." })
	for _, names := range []*[]string{&out.trees, &out.dirs, &out.globs} {
		slices.Sort(*names)
		*names = slices.Compact(*names)
	}
	return out
}

var globEscaper = strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`)

// followLinks returns the symbolic links on the way to a file, each named without
// those above it, and where they lead.
func followLinks(file string) (links []string, target string) {
	sep := string(filepath.Separator)
	root := filepath.VolumeName(file) + sep
	target, rest := root, strings.Split(strings.TrimPrefix(file, root), sep)
	for len(rest) > 0 {
		next := filepath.Join(target, rest[0])
		rest = rest[1:]
		to, err := os.Readlink(next)
		if err != nil || len(links) >= 40 { // not a link, or a circle of them
			target = next
			continue
		}
		links = append(links, next)
		if filepath.IsAbs(to) {
			root = filepath.VolumeName(to) + sep
			target, to = root, strings.TrimPrefix(to, root)
		}
		rest = append(strings.Split(filepath.FromSlash(to), sep), rest...)
	}
	return links, target
}

func (d dependencies) specs() []string {
	var out []string
	for _, name := range d.trees {
		out = append(out, ":(top,literal)"+name)
	}
	for _, name := range d.dirs {
		out = append(out, ":(top,glob)"+path.Join(globEscaper.Replace(name), "*"))
	}
	for _, glob := range d.globs {
		out = append(out, ":(top,glob)"+glob, ":(top,glob)"+glob+"/**")
	}
	return out
}

// has reports whether a file of the repository is among them.
func (d dependencies) has(name string) bool {
	if slices.Contains(d.dirs, path.Dir(name)) {
		return true
	}
	for p := name; p != "."; p = path.Dir(p) {
		if slices.Contains(d.trees, p) || slices.ContainsFunc(d.globs, func(glob string) bool {
			ok, _ := path.Match(glob, p)
			return ok
		}) {
			return true
		}
	}
	return false
}

var configFiles = []string{":(top,glob)**/" + config.FileName, ":(top,glob)**/go.mod", ":(top,glob)**/" + rulesDir + "/**"}

// ConfigsAt returns the configurations at ref, or nil when the change touched none.
// more is what else the ones now depend on, which the copy has too.
func (r *Repo) ConfigsAt(ref Reference, more Depends) (*Configs, error) {
	deps := r.dependencies(more)
	differ, added := r.touched(ref, deps)
	touched, err := differ()
	if err == nil && len(touched) == 0 {
		touched, err = added()
	}
	if err != nil || len(touched) == 0 {
		return nil, err
	}
	dir, remove, err := tempdir.Make("golyze-configs-")
	if err != nil {
		return nil, err
	}
	c := &Configs{tmp: dir, remove: remove, repo: r}
	if c.tmp, err = filepath.EvalSymlinks(dir); err == nil {
		c.Dir = filepath.Join(c.tmp, strings.Repeat("r"+string(filepath.Separator), 30))
		if err = tempdir.MkdirIn(c.tmp, c.Dir); err == nil {
			err = c.checkOut(ref, deps)
		}
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// TouchedConfigs returns the names of the files for which ConfigsAt makes a copy.
func (r *Repo) TouchedConfigs(ref Reference, more Depends) ([]string, error) {
	differ, added := r.touched(ref, r.dependencies(more))
	names, err := differ()
	if err != nil {
		return nil, err
	}
	others, err := added()
	return append(names, others...), err
}

// touched returns the functions that ask git which configurations, and what else they
// depend on, differ from ref, and which are new and not added.
func (r *Repo) touched(ref Reference, deps dependencies) (differ, added func() ([]string, error)) {
	specs := append(slices.Clone(configFiles), deps.specs()...)
	ask := func(args ...string) func() ([]string, error) {
		return func() ([]string, error) {
			out, err := r.git(call{}, slices.Concat(args, []string{"--"}, specs)...)
			return strings.FieldsFunc(string(out), func(c rune) bool { return c == 0 }), err
		}
	}
	return ask("diff-index", "--name-only", "-z", "--no-renames", "--no-relative", "--ignore-submodules=all", ref.Commit),
		ask("ls-files", "-z", "--others", "--exclude-standard", "--full-name")
}

// Close removes the copy.
func (c *Configs) Close() { c.remove() }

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

func (c *Configs) checkOut(ref Reference, deps dependencies) error {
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
		if base := path.Base(name); base == config.FileName || base == "go.mod" || rulesOf(name) != "" || deps.has(name) {
			next = append(next, name)
		}
	}
	done := map[string]bool{}
	for len(next) > 0 {
		// With --prefix, git would make the directory again after a signal removed it.
		env := append(slices.Clone(index.env), "GIT_WORK_TREE="+c.Dir, "GIT_LFS_SKIP_SMUDGE=1")
		if _, err := c.repo.git(call{env: env, stdin: strings.NewReader(strings.Join(next, "\x00") + "\x00")}, "checkout-index", "-z", "--stdin", "--force"); err != nil {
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
	return c.copyIgnored(deps.files, there)
}

// copyIgnored copies the files that git ignores, as generated code, from the
// working tree. Without them, rules that read them would seem to have changed.
func (c *Configs) copyIgnored(files []string, there map[string]bool) error {
	var specs []string
	read := map[string]bool{}
	for _, file := range files {
		if name, ok := c.repo.Rel(file); ok && !there[name] {
			specs = append(specs, ":(top,literal)"+name)
			read[name] = true
		}
	}
	if len(specs) == 0 {
		return nil
	}
	var ignored []string
	// A package can embed more files than one command line takes.
	for some := range slices.Chunk(specs, 500) {
		out, err := c.repo.git(call{}, append([]string{"ls-files", "-z", "--full-name", "--others", "--ignored", "--exclude-standard", "--"}, some...)...)
		if err != nil {
			return err
		}
		ignored = append(ignored, strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")...)
	}
	// A directory can have been a link at the reference, which the copy then has
	// too: it must not lead a write out of the copy, or onto a file of it.
	root, err := os.OpenRoot(c.Dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for _, name := range ignored {
		// A name can be that of a directory, which lists all that is in it.
		if !read[name] {
			continue
		}
		data, err := os.ReadFile(c.repo.path(name))
		if err != nil {
			return err
		}
		if root.MkdirAll(path.Dir(name), 0o755) != nil {
			continue // the rules then seem to have changed
		}
		file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			continue
		}
		_, err = file.Write(data)
		if err = errors.Join(err, file.Close()); err != nil {
			return err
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
			// An absolute link would be read in the working tree, as it is now.
			if _, ok := c.repo.Rel(to); ok && filepath.IsAbs(to) {
				c.relink(name, c.Path(to))
			}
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

// relink makes a link of the copy lead to another place. With names that differ in
// case only, a directory above it can have turned into a link, which must not lead
// the change out of the copy.
func (c *Configs) relink(name, to string) {
	root, err := os.OpenRoot(c.Dir)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	if root.Remove(name) == nil {
		_ = root.Symlink(to, name)
	}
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
