package worker

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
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
	write("rules/go.mod", "module example.com/rules\n")
	write("rules/rules.go", "package rules\n\nimport (\n\t_ \"example.com/m/lib\"\n\t_ \"example.com/rules/words\"\n)\n")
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
	key := func() [32]byte {
		t.Helper()
		h := sha256.New()
		if err := hashInputs(h, []ruleModule{{"example.com/rules", filepath.Join(root, "rules")}}, map[string]string{"example.com/m": root}, nil); err != nil {
			t.Fatal(err)
		}
		return [32]byte(h.Sum(nil))
	}
	last := key()
	if key() != last {
		t.Fatal("the key changes without an edit")
	}
	for _, tc := range []struct {
		name, file, content string
		changes             bool
	}{
		{"rule", "rules/rules.go", "package rules\n\nimport (\n\t_ \"example.com/m/lib\"\n\t_ \"example.com/rules/words\"\n)\n\nvar X int\n", true},
		{"embedded file", "rules/words/list.txt", "b\n", true},
		{"file in an embedded directory", "rules/words/extra/one.txt", "b\n", true},
		{"file added to an embedded directory", "rules/words/extra/two.txt", "a\n", true},
		{"file nothing embeds", "rules/words/notes.txt", "b\n", false},
		{"imported package of a replaced module", "lib/lib.go", "package lib\n\nimport _ \"example.com/m/lib/deep\"\n\nvar X int\n", true},
		{"file added to it", "lib/more.go", "package lib\n", true},
		{"package it imports", "lib/deep/deep.go", "package deep\n\nimport _ \"embed\"\n\n//go:embed deep.txt\nvar deep []byte\n", true},
		{"file that package embeds", "lib/deep/deep.txt", "b\n", true},
		{"go.mod of a replaced module", "go.mod", "module example.com/m\n\ngo 1.27\n", true},
		{"test in it", "lib/lib_test.go", "package lib\n\nvar T int\n", false},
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
	key := func(dir string) [32]byte {
		t.Helper()
		h := sha256.New()
		if err := hashInputs(h, []ruleModule{{"example.com/rules", filepath.Join(root, dir)}}, nil, nil); err != nil {
			t.Fatal(err)
		}
		return [32]byte(h.Sum(nil))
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
