package printf

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/checker"
	"golang.org/x/tools/go/packages"
)

// The interface is below the methods, so their kinds are known when it is looked at.
const twoKinds = `package a

import "fmt"

type printer struct{}

func (printer) Log(format string, args ...any) { fmt.Println(args...) }

type formatter struct{}

func (formatter) Log(format string, args ...any) { fmt.Printf(format, args...) }

type Logger interface {
	Log(format string, args ...any)
}

var _, _ Logger = printer{}, formatter{}

func use(l Logger) {
	l.Log("%d", "x")
	l.Log("plain", 1)
}
`

// An interface method takes the kind of the last of its implementations.
func TestKindsOfImplementations(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{"go.mod": "module example.com/a\n\ngo 1.27\n", "a.go": twoKinds} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pkgs, err := packages.Load(&packages.Config{Dir: dir, Mode: packages.LoadSyntax}, ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) != 1 || len(pkgs[0].Errors) > 0 {
		t.Fatalf("loaded %v with %v", pkgs, pkgs[0].Errors)
	}
	runs := map[int]int{}
	for range 50 {
		graph, err := checker.Analyze([]*analysis.Analyzer{Analyzer}, pkgs, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := graph.Roots[0].Err; err != nil {
			t.Fatal(err)
		}
		runs[len(graph.Roots[0].Diagnostics)]++
	}
	if len(runs) != 1 {
		t.Errorf("runs on the same code by the number of their findings: %v, want one number", runs)
	}
}
