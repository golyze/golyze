package cli

import (
	"flag"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var lspSequences = flag.Int("lsp-sequences", 2, "how many random sequences TestLSPSequences makes")

// lspTexts are what each file can hold, or "" for no file. The module compiles with any
// choice of them: for code that does not, golyze run shows less than an editor.
var lspTexts = map[string][]string{
	".golyze.yaml": {
		lspFiles[".golyze.yaml"],
		"rules:\n  staticcheck/SA1019: warning\n  unused/unused-object: error\n",
		"rules:\n  staticcheck/SA1019: error\n  unused/unused-object: error\nignores: [\"c/**\"]\n",
		"rules:\n  staticcheck/SA1019: error\noverrides:\n  - files: [\"b/**\"]\n    rules:\n      staticcheck/SA1019: off\n      staticcheck/S1002: error\n",
	},
	"a/a.go": {
		"package a\n\n// Deprecated: do not.\nfunc Load() error { return nil }\n",
		"package a\n\nfunc Load() error { return nil }\n",
		"package a\n\n// A line.\n\n// Deprecated: use another.\nfunc Load() error { return nil }\n\nfunc Same(b bool) bool { return b == true }\n",
	},
	"a/more.go": {"", "package a\n\nfunc unusedMore() {}\n", "package a\n\nfunc init() { helper() }\n", "//go:build never\n\npackage a\n\nfunc unusedNever() {}\n"},
	// Without it, more.go could not call helper.
	"a/helper.go": {"package a\n\nfunc helper() {}\n", "package a\n\n// Two lines.\n// Two.\nfunc helper() {}\n\nfunc unusedToo() {}\n"},
	"a/a_test.go": {"", "package a\n\nimport \"testing\"\n\nfunc TestHelper(t *testing.T) { helper() }\n", "package a_test\n\nimport \"example.com/m/a\"\n\nvar _ = a.Load()\n"},
	"b/b.go": {
		"package b\n\nimport \"example.com/m/a\"\n\nfunc G() {\n\t_ = a.Load()\n}\n",
		"package b\n\nimport \"example.com/m/a\"\n\nfunc G(b bool) error {\n\tif b == true {\n\t\treturn nil\n\t}\n\treturn a.Load()\n}\n",
		"package b\n\nfunc unusedInB() {}\n",
	},
	"b/sub/sub.go": {"", "package sub\n\nimport \"example.com/m/a\"\n\nvar Err = a.Load()\n", "package sub\n\nfunc unusedInSub() {}\n"},
	"c/c.go":       {"package c\n\nimport \"example.com/m/a\"\n\nvar Err = a.Load()\n", "package c\n\nfunc unusedInC() {}\n", "package c\n"},
}

// Whatever happens to the files in the editor and on disk, the editor shows in the end what
// golyze run finds in the code that it has.
func TestLSPSequences(t *testing.T) {
	for seed := range *lspSequences {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			r := rand.New(rand.NewPCG(uint64(seed), 1))
			files := map[string]string{"go.mod": lspFiles["go.mod"], rulesFile: lspFiles[rulesFile]}
			names := slices.Sorted(maps.Keys(lspTexts))
			for _, name := range names {
				if text := lspTexts[name][0]; text != "" {
					files[name] = text
				}
			}
			module(t, files)
			dir := workingDir(t)
			e := startEditor(t, "", false, dir)
			open := map[string]string{} // the text in the editor, by path
			var steps []string
			for range 12 {
				for range 1 + r.IntN(3) {
					name := names[r.IntN(len(names))]
					path := filepath.Join(dir, filepath.FromSlash(name))
					choice := r.IntN(len(lspTexts[name]))
					text := lspTexts[name][choice]
					_, isOpen := open[path]
					step := ""
					switch what := r.IntN(5); {
					case what == 0 && isOpen:
						step = "close"
						e.notify("textDocument/didClose", map[string]any{"textDocument": e.document(path)})
						delete(open, path)
						delete(e.open, path)
					case what <= 1 && text != "" && strings.HasSuffix(name, ".go"):
						step = "edit"
						e.edits(path, text)
						open[path] = text
					case what == 2 && text != "" && strings.HasSuffix(name, ".go"):
						step = "save"
						e.saves(path, text)
						open[path] = text
					case text == "" && !isOpen:
						step = "delete"
						_ = os.Remove(path)
						e.sees(path)
					case text != "":
						step = "write"
						put(t, map[string]string{name: text})
						e.sees(path)
					default:
						continue
					}
					steps = append(steps, fmt.Sprintf("%s %s %d", step, name, choice))
				}
				// A change that is not saved waits for the next save.
				name := []string{"a/a.go", "a/helper.go", "b/b.go", "c/c.go"}[r.IntN(4)]
				choice := r.IntN(len(lspTexts[name]))
				path := filepath.Join(dir, filepath.FromSlash(name))
				open[path] = lspTexts[name][choice]
				e.saves(path, open[path])
				steps = append(steps, fmt.Sprintf("save %s %d, settle", name, choice))
				e.settle()
				if e.wantRun(dir, open); t.Failed() {
					t.Fatalf("after %s", strings.Join(steps, ", "))
				}
			}
			e.quit()
		})
	}
}
