package worker

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/gocmd"
)

// TestHashInputs edits files around a rule module and checks which edits
// change the key of its binary.
func TestHashInputs(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("rules/go.mod", "module example.com/rules\n\nreplace (\n\texample.com/m => ..\n\texample.com/m/near v1.0.0 => ../elsewhere\n\texample.com/m/near v1.1.0 => ../gone\n\texample.com/m/near => ../any\n)\n")
	write("rules/rules.go", "package rules\n\nimport (\n\t_ \"example.com/m/lib\"\n\t_ \"example.com/m/near/x\"\n\t_ \"example.com/rules/words\"\n)\n")
	write("elsewhere/go.mod", "module example.com/m/near\n")
	write("elsewhere/x/x.go", "package x\n")
	write("any/go.mod", "module example.com/m/near\n")
	write("any/x/x.go", "package x\n")
	write("rules/words/words.go", "package words\n\nimport _ \"embed\"\n\n//go:embed list.txt extra\nvar list string\n")
	write("rules/words/list.txt", "a\n")
	write("rules/words/extra/one.txt", "a\n")
	write("rules/words/notes.txt", "a\n")
	write("go.mod", "module example.com/m\n")
	write("lib/lib.go", "package lib\n\nimport _ \"example.com/m/lib/deep\"\n")
	write("lib/lib_test.go", "package lib\n")
	write("lib/deep/deep.go", "package deep\n\nimport _ \"embed\"\n\n//go:embed deep.txt\nvar deep string\n")
	write("lib/deep/deep.txt", "a\n")
	write("app/app.go", "package app\n")
	// These Go versions select other files than golyze's.
	write("lib/later.go", "//go:build go1.999\n\npackage lib\n\nimport _ \"example.com/m/later\"\n")
	write("lib/later_windows.go", "//go:build go1.999\n\npackage lib\n")
	write("lib/experiment.go", "//go:build goexperiment.none\n\npackage lib\n\nimport _ \"embed\"\n\n//go:embed experiment.txt\nvar text string\n")
	write("lib/experiment.txt", "a\n")
	write("lib/stub.go", "//go:build !cgo\n\npackage lib\n")
	write("lib/gen.go", "//go:build ignore\n\npackage main\n")
	write("later/later.go", "package later\n")
	cacheDir := t.TempDir()
	key := func() string {
		t.Helper()
		b, err := identified(Options{RuleDirs: []string{filepath.Join(root, "rules")}, CacheDir: cacheDir}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return b.fullKey
	}
	last := key()
	if key() != last {
		t.Fatal("the key changes without an edit")
	}
	for _, tc := range []struct {
		name, file, content string
		changes             bool
	}{
		{"rule", "rules/rules.go", "package rules\n\nimport (\n\t_ \"example.com/m/lib\"\n\t_ \"example.com/m/near/x\"\n\t_ \"example.com/rules/words\"\n)\n\nvar X int\n", true},
		{"embedded file", "rules/words/list.txt", "b\n", true},
		{"file in an embedded directory", "rules/words/extra/one.txt", "b\n", true},
		{"file added to an embedded directory", "rules/words/extra/two.txt", "a\n", true},
		{"file nothing embeds", "rules/words/notes.txt", "b\n", false},
		{"imported package of a replaced module", "lib/lib.go", "package lib\n\nimport _ \"example.com/m/lib/deep\"\n\nvar X int\n", true},
		{"file added to it", "lib/more.go", "package lib\n", true},
		{"package it imports", "lib/deep/deep.go", "package deep\n\nimport _ \"embed\"\n\n//go:embed deep.txt\nvar deep []byte\n", true},
		{"file that package embeds", "lib/deep/deep.txt", "b\n", true},
		{"go.mod of a replaced module", "go.mod", "module example.com/m\n\ngo 1.27\n", true},
		{"package of a module with a longer path", "elsewhere/x/x.go", "package x\n\nvar X int\n", true},
		{"package of it for any other version", "any/x/x.go", "package x\n\nvar X int\n", true},
		{"test in it", "lib/lib_test.go", "package lib\n\nvar T int\n", false},
		{"file for a later Go", "lib/later.go", "//go:build go1.999\n\npackage lib\n\nimport _ \"example.com/m/later\"\n\nvar L int\n", true},
		{"package that only it imports", "later/later.go", "package later\n\nvar X int\n", true},
		{"file for an experiment", "lib/experiment.go", "//go:build goexperiment.none\n\npackage lib\n\nimport _ \"embed\"\n\n//go:embed experiment.txt\nvar text []byte\n", true},
		{"file that it embeds", "lib/experiment.txt", "b\n", true},
		{"file for a build without cgo", "lib/stub.go", "//go:build !cgo\n\npackage lib\n\nvar S int\n", true},
		{"file for a later Go on another system", "lib/later_windows.go", "//go:build go1.999\n\npackage lib\n\nvar W int\n", false},
		{"program that no build has", "lib/gen.go", "//go:build ignore\n\npackage main\n\nvar X int\n", false},
		{"package of a replaced module no rule uses", "app/app.go", "package app\n\nvar X int\n", false},
	} {
		write(tc.file, tc.content)
		k := key()
		if (k != last) != tc.changes {
			t.Errorf("%s: key changed: %v, want %v", tc.name, k != last, tc.changes)
		}
		last = k
	}
}

// TestHashInputsThroughLinks does the same with a rule module that is reached
// through a symbolic link and has more of them.
func TestHashInputsThroughLinks(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Skip(err)
		}
	}
	write("shared/go.mod", "module example.com/rules\n")
	write("shared/rules.go", "package rules\n\nimport _ \"example.com/rules/words\"\n")
	write("words/words.go", "package words\n\nimport _ \"example.com/rules/words/deep\"\n")
	write("words/deep/deep.go", "package deep\n\nimport _ \"embed\"\n\n//go:embed deep.txt\nvar deep string\n")
	write("words/deep/deep.txt", "a\n")
	write("app/app.go", "package app\n")
	link("shared", "rules")
	link("shared", "other")
	link("../words", "shared/words")
	link("..", "shared/repository")
	cacheDir := t.TempDir()
	key := func(dir string) string {
		t.Helper()
		b, err := identified(Options{RuleDirs: []string{filepath.Join(root, dir)}, CacheDir: cacheDir}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return b.fullKey
	}
	last := key("rules")
	if key("rules") != last {
		t.Fatal("the key changes without an edit")
	}
	if key("other") == last {
		t.Error("two rule directories that link to the same one share a key")
	}
	for _, tc := range []struct {
		name, file, content string
		changes             bool
	}{
		{"rule in a linked module", "shared/rules.go", "package rules\n\nimport _ \"example.com/rules/words\"\n\nvar X int\n", true},
		{"go.mod of it", "shared/go.mod", "module example.com/rules\n\ngo 1.27\n", true},
		{"linked package", "words/words.go", "package words\n\nimport _ \"example.com/rules/words/deep\"\n\nvar X int\n", true},
		{"package below it", "words/deep/deep.go", "package deep\n\nimport _ \"embed\"\n\n//go:embed deep.txt\nvar deep []byte\n", true},
		{"file that package embeds", "words/deep/deep.txt", "b\n", true},
		{"file behind a link no rule imports", "app/app.go", "package app\n\nvar X int\n", false},
	} {
		write(tc.file, tc.content)
		k := key("rules")
		if (k != last) != tc.changes {
			t.Errorf("%s: key changed: %v, want %v", tc.name, k != last, tc.changes)
		}
		last = k
	}
}

// TestSnapshot has the go command list what it compiles, by the names that it has for
// the files. One that the snapshot has by another name would be compiled from the
// original.
func TestSnapshot(t *testing.T) {
	root, work := realTemp(t), realTemp(t)
	writeFiles(t, root, map[string]string{
		"shared/go.mod":     "module example.com/rules\n\ngo 1.26\n\nrequire example.com/m v0.0.0\n\nreplace example.com/m => ../link\n",
		"shared/rules.go":   "package rules\n\nimport (\n\t_ \"example.com/m/lib\"\n\t_ \"example.com/rules/words\"\n)\n",
		"words/words.go":    "package words\n\nimport \"embed\"\n\n//go:embed list.txt extra\nvar list embed.FS\n",
		"words/list.txt":    "a\n",
		"words/extra/a.txt": "a\n",
		"m/go.mod":          "module example.com/m\n\ngo 1.26\n",
		"m/lib/lib.go":      "package lib\n",
	})
	for link, to := range map[string]string{"rules": "shared", "shared/words": "../words", "link": "m"} {
		if err := os.Symlink(to, filepath.Join(root, link)); err != nil {
			t.Skip(err)
		}
	}
	rules := filepath.Join(root, "rules")
	mf, err := readMod(rules)
	if err != nil {
		t.Fatal(err)
	}
	in, err := readInputs([]ruleModule{{"example.com/rules", rules}}, replacedDirs(mf, rules), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	writeFiles(t, work, map[string]string{"go.work": "go 1.26\n\nuse (\n" + useLines([]string{rules}) + ")\n"})
	out, err := gocmd.In{Dir: work, Env: append(os.Environ(), "GOWORK="+filepath.Join(work, "go.work"), "GOFLAGS=-mod=readonly")}.Output(t.Context(), "list", "-deps", "-json=Dir,Standard,GoFiles,EmbedFiles", "example.com/rules")
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for dec := json.NewDecoder(bytes.NewReader(out)); dec.More(); {
		var p builtPackage
		if err := dec.Decode(&p); err != nil {
			t.Fatal(err)
		}
		for _, name := range slices.Concat(p.GoFiles, p.EmbedFiles) {
			if !p.Standard {
				listed = append(listed, filepath.Join(p.Dir, filepath.FromSlash(name)))
			}
		}
	}
	slices.Sort(listed)
	if got := slices.Sorted(maps.Keys(in.compiled)); len(got) != 5 || !slices.Equal(got, listed) {
		t.Errorf("the snapshot has\n%s\nand the go command compiles\n%s", strings.Join(got, "\n"), strings.Join(listed, "\n"))
	}
	if err := in.writeSnapshot(work); err != nil {
		t.Fatal(err)
	}
	for name, from := range in.compiled {
		if b, err := os.ReadFile(filepath.Join(work, snapshotDir, name)); err != nil || string(b) != string(in.text[from]) {
			t.Errorf("the copy of %s is %q: %v", name, b, err)
		}
	}
	// The compiler, in the directory of the package, and the go command name the copies.
	file := filepath.Join(root, "m", "lib", "lib.go")
	for _, dir := range []string{filepath.Dir(file), work, ""} {
		name := filepath.Join(work, snapshotDir, file)
		if dir != "" {
			if name, err = filepath.Rel(dir, name); err != nil {
				t.Fatal(err)
			}
		}
		if got, want := in.originals(name+":1:1: x\n", work), file+":1:1: x\n"; got != want {
			t.Errorf("%s is named %s", name, got)
		}
	}
}
