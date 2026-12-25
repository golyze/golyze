package changed

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

// local resolves a path in a module or workspace file of the tree. An absolute
// one names a directory of the working tree, or one next to the repository, so
// it stands for what the tree has in its place.
func (t *Tree) local(file, name string) string {
	dir := local(file, name)
	if !filepath.IsAbs(filepath.FromSlash(name)) {
		return dir
	}
	if _, in := relTo(t.root, dir); in {
		return dir
	}
	if _, in := t.repo.Rel(dir); !in {
		if real := resolved(dir); real != dir {
			if _, in := t.repo.Rel(real); in {
				return t.Path(real)
			}
		}
		// Such as /tmp, which is a link on macOS. A relative path in the
		// directory has to lead to the tree's copy of the repository.
		dir = filepath.Join(resolved(filepath.Dir(dir)), filepath.Base(dir))
	}
	return t.Path(dir)
}

// resolved returns a path without symbolic links, as far as it exists.
func resolved(name string) string {
	for dir, rest := name, ""; ; dir, rest = filepath.Dir(dir), filepath.Join(filepath.Base(dir), rest) {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest)
		}
		if dir == filepath.Dir(dir) {
			return name
		}
	}
}

// relativeAll makes the absolute paths relative in the files that decide which
// modules the go command uses in the tree. As written, those would lead it to
// the working tree. It returns the directories that the files name.
func (t *Tree) relativeAll(in *os.Root) ([]string, error) {
	var mods, dirs []string
	if work := t.goWork(); work != "" {
		paths, err := t.relative(in, work, filepath.Dir(work))
		if err != nil {
			return nil, err
		}
		for _, p := range paths {
			if dirs = append(dirs, p.dir); p.used {
				mods = append(mods, filepath.Join(p.dir, "go.mod"))
			}
		}
	}
	mod := t.up("go.mod")
	if mod != "" {
		mods = append(mods, mod)
	}
	from := map[string]string{} // where the paths of a file start, if not next to it
	if name := modFlag(t.goFlags()); name != "" && mod != "" {
		mods = append(mods, name)
		from[name] = filepath.Dir(mod)
	}
	for _, mod := range mods {
		paths, err := t.relative(in, mod, cmp.Or(from[mod], filepath.Dir(mod)))
		if err != nil {
			return nil, err
		}
		for _, p := range paths {
			dirs = append(dirs, p.dir)
		}
	}
	return dirs, nil
}

// relative does it for one file, whose paths start at dir, and returns them.
// The file of a module outside the repository becomes one of the tree when a
// path in it leads into the repository. Otherwise it stays the user's, and its
// absolute paths, which are then left out here, lead to the same as before.
func (t *Tree) relative(in *os.Root, file, dir string) ([]dirPath, error) {
	from, own := file, false
	if isFile(file) {
		_, own = relTo(t.root, resolved(file))
	} else if _, inRepo := t.name(file); !inRepo {
		from = t.Original(file)
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return nil, nil // go reports it
	}
	paths := pathsOf(file, data)
	for i, p := range paths {
		paths[i].dir = t.local(filepath.Join(dir, "go.mod"), p.path)
		if _, ok := relTo(t.root, p.path); ok || !filepath.IsAbs(filepath.FromSlash(p.path)) {
			continue
		}
		if paths[i].to, err = directoryPath(dir, paths[i].dir); err != nil {
			return nil, err
		}
		if _, ok := t.name(paths[i].dir); ok {
			own = true
		}
	}
	if !own {
		return slices.DeleteFunc(paths, func(p dirPath) bool { return p.to != "" }), nil
	}
	if text := replacePaths(data, paths); !bytes.Equal(text, data) {
		return paths, t.replace(in, file, text)
	}
	return paths, nil
}

// vendoredReplaces starts the lines that relativeVendor adds to a
// vendor/modules.txt.
const vendoredReplaces = "\n// golyze: only the go.work of this copy replaces these.\n"

// relativeVendors does for vendor/modules.txt what relative does for the files
// that it has to agree with, since the go command compares their paths.
func (t *Tree) relativeVendors(in *os.Root, replaces *workspaceReplaces) error {
	work, mod := t.goWork(), t.up("go.mod")
	if os.Getenv("GOWORK") == "off" {
		work = "" // see Command
	}
	if work != "" {
		if err := t.relativeVendor(in, filepath.Dir(work), replaces); err != nil {
			return err
		}
	}
	if mod != "" && (work == "" || filepath.Dir(mod) != filepath.Dir(work)) {
		return t.relativeVendor(in, filepath.Dir(mod), t.moduleReplaces(mod))
	}
	return nil
}

// relativeVendor does it for the vendor directory in dir. For a directory that
// replaces a module, it writes the words that the go command expects: the go.mod
// of a module outside the repository can keep an absolute path. The file can
// have the words of the run before, which GOWORK=off makes different ones.
func (t *Tree) relativeVendor(in *os.Root, dir string, replaces *workspaceReplaces) error {
	file := filepath.Join(dir, "vendor", "modules.txt")
	if _, inRepo := t.name(file); !inRepo {
		return nil // the user's, behind a link
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	// The tree can have the lines of the run before.
	text, _, _ := bytes.Cut(data, []byte(vendoredReplaces))
	lines := bytes.SplitAfter(text, []byte("\n"))
	for i, line := range lines {
		start, end, ok := strings.Cut(string(line), " => ")
		name := strings.TrimRight(end, "\r\n")
		old, isModule := strings.CutPrefix(start, "# ")
		if !ok || !isModule || !modfile.IsDirectoryPath(name) {
			continue
		}
		at, to := t.local(filepath.Join(dir, "go.mod"), name), name
		if filepath.IsAbs(filepath.FromSlash(name)) {
			if to, err = directoryPath(dir, at); err != nil {
				return err
			}
		}
		path, version, _ := strings.Cut(old, " ")
		if r := replaces.find(module.Version{Path: path, Version: version}); r.to == (module.Version{Path: at}) {
			to = r.vendored
		}
		lines[i] = []byte(start + " => " + to + end[len(name):])
	}
	text = bytes.Join(lines, nil)
	if added := replaces.addedLines(); added != "" {
		text = slices.Concat(text, []byte(vendoredReplaces+added))
	}
	if bytes.Equal(text, data) {
		return nil
	}
	return t.replace(in, file, text)
}

// replace writes a file of the tree, never through a symbolic link, which can
// lead to a file of the user.
func (t *Tree) replace(in *os.Root, file string, data []byte) error {
	name, ok := relTo(t.root, file)
	err := fs.ErrInvalid
	if ok {
		if err = in.MkdirAll(filepath.Dir(name), 0o755); err == nil {
			if err = in.Remove(name); err == nil || errors.Is(err, fs.ErrNotExist) {
				err = in.WriteFile(name, data, 0o600)
			}
		}
	}
	if err != nil {
		return fmt.Errorf("%s has an absolute path that cannot be made relative in the copy of the repository: %w", t.Original(file), err)
	}
	return nil
}

// directoryPath returns the path from dir as the go command writes it in
// vendor/modules.txt.
func directoryPath(dir, to string) (string, error) {
	rel, err := filepath.Rel(dir, to)
	if err != nil {
		return "", err
	}
	if rel = filepath.ToSlash(rel); !modfile.IsDirectoryPath(rel) {
		rel = "./" + rel
	}
	return rel, nil
}

// dirPath is the path of a directory in a module or workspace file.
type dirPath struct {
	path string
	line *modfile.Line // that it ends
	used bool          // the workspace has the module in it
	dir  string        // where the tree has it
	to   string        // what to write in its place, or ""
}

// pathsOf returns the directories that a module or workspace file names, and
// none for a file with an error, which go reports.
func pathsOf(file string, data []byte) []dirPath {
	var out []dirPath
	var replaced []*modfile.Replace
	if filepath.Ext(file) == ".work" {
		f, err := modfile.ParseWork(file, data, nil)
		if err != nil {
			return nil
		}
		for _, u := range f.Use {
			out = append(out, dirPath{path: u.Path, line: u.Syntax, used: true})
		}
		replaced = f.Replace
	} else {
		f, err := modfile.Parse(file, data, nil)
		if err != nil {
			return nil
		}
		replaced = f.Replace
	}
	for _, r := range replaced {
		if r.New.Version == "" {
			out = append(out, dirPath{path: r.New.Path, line: r.Syntax})
		}
	}
	return out
}

// replacePaths writes the new paths into the text of the file. modfile.Format
// would change its lines too, and findings are matched by their lines.
func replacePaths(data []byte, paths []dirPath) []byte {
	paths = slices.DeleteFunc(slices.Clone(paths), func(p dirPath) bool { return p.to == "" })
	slices.SortFunc(paths, func(a, b dirPath) int { return cmp.Compare(a.line.Start.Byte, b.line.Start.Byte) })
	var out []byte
	done := 0
	for _, p := range paths {
		start, end := p.line.Start.Byte, p.line.End.Byte
		for text := string(data[start:end]); start < end; start, text = start+1, text[1:] {
			if text == p.path {
				break
			}
			if s, err := strconv.Unquote(text); err == nil && s == p.path {
				break
			}
		}
		out = append(append(out, data[done:start]...), modfile.AutoQuote(p.to)...)
		done = end
	}
	return append(out, data[done:]...)
}
