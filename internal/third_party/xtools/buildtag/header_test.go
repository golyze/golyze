package buildtag

import (
	"fmt"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
)

func diagnose(name string, content []byte) []string {
	var out []string
	pass := &analysis.Pass{Fset: token.NewFileSet()}
	pass.Report = func(d analysis.Diagnostic) {
		out = append(out, fmt.Sprintf("%s: %s", pass.Fset.Position(d.Pos), d.Message))
	}
	var check checker
	check.init(pass)
	tf := pass.Fset.AddFile(name, -1, len(content))
	tf.SetLinesForContent(content)
	check.file(token.Pos(tf.Base()), string(content))
	check.finish()
	return out
}

// TestHeaderEnd checks that the start of a file up to headerEnd gets the
// diagnostics the whole file gets, on examples and on every file other
// than Go source under the directories GOLYZE_HEADER_CORPUS lists.
func TestHeaderEnd(t *testing.T) {
	compare := func(name string, content []byte) bool {
		end := headerEnd(string(content))
		if end < 0 {
			return false
		}
		if got, want := diagnose(name, content[:end]), diagnose(name, content); !slices.Equal(got, want) {
			t.Errorf("%s: the start up to %d gets %q, the whole file %q", name, end, got, want)
		}
		return true
	}
	examples := []string{
		"// +build linux\n// +build darwin\n\n//go:build linux\n",
		"//go:build linux && amd64\n// +build linux\n\nint x;\n",
		"//go:build !(\n\nint x;\n",
		"//go:debug x=1\nint x;\n",
		"/* license\n */\n//go:build linux && amd64\n// +build linux\n\nint x;\n",
		"/* license */\n\n//go:debug x=1\n//go:build !(\nint x;\n",
		"// a\n  // indented\n\n//go:build linux\n// +build darwin\n\nint x;\n",
		"/* a */ /* b\n*/\n\n//go:debug x=1\n// +build linux\n//go:build darwin\nx\n",
	}
	for i, src := range examples {
		compare(fmt.Sprintf("example%d.c", i), []byte(src))
	}
	// An example with a diagnostic past a block comment, where the first
	// pass or a shorter read would stop.
	if diagnose("x.c", []byte(examples[4])) == nil {
		t.Errorf("example 4 has no diagnostic to compare")
	}
	corpus := os.Getenv("GOLYZE_HEADER_CORPUS")
	if corpus == "" {
		return
	}
	var files, whole int
	for _, root := range filepath.SplitList(corpus) {
		filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			switch strings.ToLower(filepath.Ext(path)) {
			case ".c", ".h", ".s", ".cc", ".cpp", ".cxx", ".hh", ".hpp", ".hxx", ".m", ".f", ".for", ".f90", ".swig", ".swigcxx":
			default:
				return nil
			}
			content, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			files++
			if !compare(path, content) {
				whole++
			}
			return nil
		})
	}
	t.Logf("%d files, %d read whole", files, whole)
}
