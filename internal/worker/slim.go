package worker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// slimStub stands in for the built-in linters. Prototype.
const slimStub = `package linters

import (
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
)

const NolintExpectPrefix = "nolint-expect:"

var golangciMigrations = map[string]func(l *Linter, s map[string]any) (map[string]map[string]any, error){}

func Views() map[*analysis.Analyzer]bool { return map[*analysis.Analyzer]bool{inspect.Analyzer: true} }

func SetStdExport(func(path string) []byte) {}

type UnknownOptionError struct{ Key string }

func (e *UnknownOptionError) Error() string { return e.Key }
`

// slimOverlay writes a build overlay that drops the built-in linters.
func slimOverlay(src, dir string) (string, error) {
	d := filepath.Join(src, "internal", "linters")
	es, err := os.ReadDir(d)
	if err != nil {
		return "", err
	}
	stub := filepath.Join(dir, "stub.go.txt")
	if err := os.WriteFile(stub, []byte(slimStub), 0o644); err != nil {
		return "", err
	}
	m := map[string]string{}
	for _, e := range es {
		switch n := e.Name(); {
		case n == "standard.go":
			m[filepath.Join(d, n)] = stub
		case n != "linters.go" && strings.HasSuffix(n, ".go"):
			m[filepath.Join(d, n)] = ""
		}
	}
	b, err := json.Marshal(map[string]any{"Replace": m})
	if err != nil {
		return "", err
	}
	p := filepath.Join(dir, "overlay.json")
	return p, os.WriteFile(p, b, 0o644)
}
