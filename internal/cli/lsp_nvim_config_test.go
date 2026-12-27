package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// One golyze serves the modules of a go.work, so that a change of one updates the
// findings of another.
func TestNeovimWorkspace(t *testing.T) {
	n := neovimSetup(t, `cmd = { "golyze", "lsp" }`)
	ws := filepath.Join(n.project, "ws")
	for name, text := range map[string]string{
		"go.work":      "go 1.27\n\nuse (\n\t./app\n\t./lib\n)\n",
		".golyze.yaml": "rules:\n  staticcheck/SA1019: error\n",
		"app/go.mod":   "module example.com/app\n\ngo 1.27\n",
		"app/main.go":  "package main\n\nimport \"example.com/lib\"\n\nfunc main() {\n\t_ = lib.Load()\n}\n",
		"lib/go.mod":   "module example.com/lib\n\ngo 1.27\n",
		"lib/lib.go":   "// Package lib loads.\npackage lib\n\n// Load loads.\n//\n// Deprecated: use Read.\nfunc Load() error { return nil }\n\n// Read reads.\nfunc Read() error { return nil }\n",
	} {
		put(t, map[string]string{filepath.Join(ws, name): text})
	}
	t.Setenv("TEST_WORKSPACE", ws)
	var result struct {
		Error   string
		Servers int
	}
	n.run(t, "testdata/neovim-workspace.lua", &result)
	if result.Error != "" {
		t.Error(result.Error)
	}
	if result.Servers != 1 {
		t.Errorf("%d servers, want 1", result.Servers)
	}
}

// The hook that applies fixes on save also serves a second project with a pinned
// golyze, which the page has configured under another name.
func TestNeovimPinnedSecondProject(t *testing.T) {
	n := neovimSetup(t, `cmd = { "mise",`, "source.fixAll.golyze")
	config, err := os.ReadFile(n.init)
	if err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile("../../docs/editors.md")
	if err != nil {
		t.Fatal(err)
	}
	// The block of the pinned golyze, for the other project.
	_, block, _ := strings.Cut(string(page), "### Use the golyze that the project pins")
	_, block, _ = strings.Cut(block, "```lua\n")
	block, _, _ = strings.Cut(block, "```")
	block = strings.NewReplacer(`"golyze",`, `"golyze_other",`, `"golyze")`, `"golyze_other")`, "~/src/my-project", "~/src/other").Replace(block)
	// The first "golyze" of the cmd stays the program.
	block = strings.Replace(block, `"--", "golyze_other",`, `"--", "golyze",`, 1)
	put(t, map[string]string{n.init: string(config) + block})
	mise := "#!/bin/sh\n[ \"$1\" = -C ] && [ \"$3 $4\" = 'exec --' ] || exit 2\ncd \"$2\" && shift 4 && exec \"$@\"\n"
	if err := os.WriteFile(filepath.Join(n.bin, "mise"), []byte(mise), 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(n.home, "src", "other")
	for name, text := range map[string]string{
		"go.mod":       "module example.com/other\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  modernize/any: error\n",
		"a/a.go":       "package a\n\nfunc F(x interface{}) {}\n",
	} {
		put(t, map[string]string{filepath.Join(other, name): text})
	}
	t.Setenv("TEST_OTHER", other)
	var result struct{ Error, Saved string }
	n.run(t, "testdata/neovim-pinned-second.lua", &result)
	if result.Error != "" {
		t.Error(result.Error)
	}
	if want := "package a\n\nfunc F(x any) {}\n"; result.Saved != want {
		t.Errorf("saved\n%s\nwant\n%s", result.Saved, want)
	}
}
