package worker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWrongPackage(t *testing.T) {
	for _, tc := range []struct{ file, content, said, want string }{
		{"rules_test.go", "package rules\n", "", "has no Go files"},
		{"rules.go", "package main\n", "", "has package main"},
		{"rules.go", "package rules\n", "./main.go:14:36: undefined: rules0.Analyzers\n", "does not declare Analyzers"},
		{"rules.go", "package rules\n", "invalid argument: rules0.Analyzers (variable of type int) for built-in len", "is no list of analyzers"},
		{"rules.go", "package rules\n", "rules.go:3:1: undefined: foo\n", ""},
	} {
		// A [ in the path is not part of a pattern.
		dir := filepath.Join(t.TempDir(), "we[i]rd")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, tc.file), []byte(tc.content), 0o644); err != nil {
			t.Fatal(err)
		}
		err := wrongPackage(dir, "rules0.Analyzers", tc.said)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%q: %v", tc.said, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), dir)):
			t.Errorf("%s %q: %v, want %q", tc.file, tc.said, err, tc.want)
		}
	}
}

func TestSourceThatIsGone(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "golyze")
	if _, err := findSource(Options{SourceDir: gone}, nil); err == nil || !strings.Contains(err.Error(), "no longer in "+gone) {
		t.Errorf("got %v", err)
	}
}
