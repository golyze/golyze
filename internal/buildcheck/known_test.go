package main

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestReadKnown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "known.yaml")
	for text, want := range map[string]string{
		"[]": "",
		"- {why: x, class: passes, inputs: [a]}\n- {why: y, class: fails, inputs: [a]}\n":  "",
		"- {class: passes, inputs: [a]}\n":                                                 "needs why",
		"- {why: x, class: passes}\n":                                                      "needs why",
		"- {why: x, class: other, inputs: [a]}\n":                                          "no class",
		"- {why: x, class: passes, inputs: [a]}\n- {why: y, class: passes, inputs: [a]}\n": "twice",
		"- {why: x, class: passes, input: [a]}\n":                                          "not found",
	} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := readKnown(path)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: got %v, want %q", text, err, want)
		}
	}
	// Run from the package's directory.
	if _, err := readKnown("known.yaml"); err != nil {
		t.Error(err)
	}
}

func TestUnknown(t *testing.T) {
	root := t.TempDir()
	const script = scriptDir + "a.txt"
	inputs := []string{script, "test/b.go", "test/c.go", "test/d.go", "test/e.go"}
	for _, name := range inputs {
		name = filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	found := []difference{
		{class: passes, name: script + ":3 in m: ./x"}, {class: passes, name: script + ":9"}, {class: fails, name: script + ":9"},
		{class: passes, name: "test/b.go"},
	}
	rest, problems := unknown(found, []knownGroup{
		{Class: "passes", Inputs: []string{script, "test/c.go", "test/gone.go", "test/d.go"}},
		{Class: "passes", OS: "other", Inputs: []string{"test/e.go"}},
		{Class: "refuses", OS: runtime.GOOS, Inputs: []string{"test/b.go"}},
	}, root, map[string]bool{script: true, "test/b.go": true, "test/c.go": true, "test/e.go": true}) // not d.go
	var names []string
	for _, d := range rest {
		names = append(names, d.class.key()+" "+d.name)
	}
	if want := []string{"fails " + script + ":9", "passes test/b.go"}; !slices.Equal(names, want) {
		t.Errorf("got %q, want %q", names, want)
	}
	if got := strings.Join(problems, "\n"); len(problems) != 3 || !strings.Contains(got, "has test/gone.go") || !strings.Contains(got, "test/c.go no longer differs (passes)") || !strings.Contains(got, "test/b.go no longer differs (refuses)") {
		t.Errorf("problems:\n%s", got)
	}
}
