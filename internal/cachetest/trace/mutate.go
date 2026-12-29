package main

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// mutation changes what is at one path. It knows how the path was used and what
// kind of file its name stands for, and nothing of what golyze records.
type mutation struct {
	path, what string
	// apply makes the change. What it replaces is put back afterwards.
	apply func(at string) error
}

func (m mutation) name() string { return m.what + " " + m.path }

const finding = "\n\nimport \"strings\"\n\nfunc Added() string { return strings.Title(\"x\") }\n"

var clause = regexp.MustCompile(`(?m)^package (\w+)`)

// mutations returns the changes for a path that was used as u in the tree at root.
func mutations(root, rel string, u use, configName string) []mutation {
	var out []mutation
	add := func(what string, apply func(at string) error) { out = append(out, mutation{rel, what, apply}) }
	write := func(what, content string) {
		add(what, func(at string) error {
			if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
				return err
			}
			return os.WriteFile(at, []byte(content), 0o644)
		})
	}
	at := filepath.Join(root, filepath.FromSlash(rel))
	info, err := os.Lstat(at)
	if err != nil {
		if u.how&missing == 0 || errors.Is(err, syscall.ENOTDIR) {
			return nil // a temporary file of the run, or a path below a file
		}
		for _, content := range contents(root, rel, configName) {
			write("create ("+content.what+")", content.text)
		}
		add("create an empty directory", func(at string) error { return os.MkdirAll(at, 0o755) })
		return out
	}
	if info.Mode().IsRegular() || info.Mode()&fs.ModeSymlink != 0 {
		add("delete", os.Remove)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return out
	}
	if info.IsDir() {
		if u.how&listed != 0 {
			pkg := packageIn(at)
			for name, content := range map[string]string{
				"added.go":         "package " + pkg + finding,
				"added_test.go":    "package " + pkg + "_test" + finding,
				"added/added.go":   "package added" + finding,
				"go.mod":           "module example.com/added\n\ngo 1.27\n",
				"added.txt":        "added\n",
				"added/data/a.txt": "added\n",
			} {
				first, _, _ := strings.Cut(name, "/")
				if _, err := os.Lstat(filepath.Join(at, first)); err == nil {
					continue
				}
				out = append(out, mutation{path.Join(rel, first), "add " + name + " as", func(p string) error {
					file := filepath.Join(filepath.Dir(p), filepath.FromSlash(name))
					if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
						return err
					}
					return os.WriteFile(file, []byte(content), 0o644)
				}})
			}
		}
		add("forbid", func(at string) error { return os.Chmod(at, 0) })
		return out
	}
	old, err := os.ReadFile(at)
	if err != nil || u.how&(read|looked) == 0 {
		return out
	}
	text := string(old)
	add("forbid", func(at string) error { return os.Chmod(at, 0) })
	write("empty", "")
	add("replace by a directory", func(at string) error {
		if err := os.Remove(at); err != nil {
			return err
		}
		return os.Mkdir(at, 0o755)
	})
	for _, edit := range textEdits {
		if to := edit.old.ReplaceAllString(text, edit.new); to != text && edit.name.MatchString(rel) {
			write(edit.what, to)
		}
	}
	return out
}

// textEdits change a word of a file, so that it stays one that its readers
// understand.
var textEdits = []struct {
	what      string
	name, old *regexp.Regexp
	new       string
}{
	{"append a line to", regexp.MustCompile(``), regexp.MustCompile(`\z`), "\n"},
	{"swap 1 and 2 in", regexp.MustCompile(``), regexp.MustCompile(`\b1\b`), "2"},
	{"swap 2 and 1 in", regexp.MustCompile(``), regexp.MustCompile(`\b2\b`), "1"},
	{"negate a comparison in", regexp.MustCompile(``), regexp.MustCompile(`!=`), "=="},
	{"add a finding to", regexp.MustCompile(`\.go$`), regexp.MustCompile(`\z`), "\nfunc added() { var unused int }\n"},
	{"add a syntax error to", regexp.MustCompile(`\.go$`), regexp.MustCompile(`\z`), "\nfunc Broken(\n"},
	{"leave out of the build", regexp.MustCompile(`\.go$`), regexp.MustCompile(`\A`), "//go:build never\n\n"},
	{"bring into the build", regexp.MustCompile(`\.go$`), regexp.MustCompile(`(?m)^//go:build .*$`), ""},
	{"deprecate all in", regexp.MustCompile(`\.go$`), regexp.MustCompile(`(?m)^(func|type|var|const) `), "// Deprecated: use another.\n$1 "},
	{"rename the package of", regexp.MustCompile(`\.go$`), regexp.MustCompile(`(?m)^package (\w+)`), "package ${1}2"},
}

type content struct{ what, text string }

// contents are what a file that was looked for and not found could hold, from
// its name, and from the files of that name or kind in the tree.
func contents(root, rel, configName string) []content {
	out := []content{{"empty", ""}}
	base := path.Base(rel)
	switch {
	case base == "go.mod":
		out = append(out, content{"another module", "module example.com/added\n\ngo 1.27\n"})
	case base == "go.work":
		// The module that is linted, which every tree has in m.
		dir := path.Dir(rel)
		use, err := filepath.Rel(dir, "m")
		if err == nil {
			out = append(out, content{"a workspace", "go 1.27\n\nuse ./" + filepath.ToSlash(use) + "\n"})
		}
	case base == "env":
		out = append(out, content{"a build tag", "GOFLAGS=-tags=never\n"})
	case base == configName:
		out = append(out, content{"no rules", "rules: {}\n"})
	case path.Ext(base) == ".go":
		out = append(out, content{"a finding", "package " + packageIn(filepath.Join(root, path.Dir(rel))) + finding})
	}
	seen := map[string]bool{"": true}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || len(seen) > 4 {
			return nil
		}
		if d.Name() == base || path.Ext(base) != "" && path.Ext(base) != ".go" && path.Ext(base) == path.Ext(d.Name()) {
			if text, err := os.ReadFile(p); err == nil && !seen[string(text)] {
				seen[string(text)] = true
				from, _ := filepath.Rel(root, p)
				out = append(out, content{"a copy of " + filepath.ToSlash(from), string(text)})
			}
		}
		return nil
	})
	return out
}

// packageIn is the name of the package in dir.
func packageIn(dir string) string {
	names, _ := fs.Glob(os.DirFS(dir), "*.go")
	for _, name := range names {
		if text, err := os.ReadFile(filepath.Join(dir, name)); err == nil && !strings.HasSuffix(name, "_test.go") {
			if m := clause.FindSubmatch(text); m != nil {
				return string(m[1])
			}
		}
	}
	return "added"
}
