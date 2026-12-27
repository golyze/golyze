package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestNeovim runs the configuration of docs/editors.md in the Neovim that
// GOLYZE_TEST_NVIM names (see `just test-neovim`).
func TestNeovim(t *testing.T) {
	n := neovimSetup(t, `cmd = { "golyze", "lsp" }`)
	var result struct {
		Error   string
		Records []struct {
			Step   string
			Shown  []neovimRange
			Marks  []neovimRange
			Loaded []string
			Run    string
		}
	}
	n.run(t, "testdata/neovim.lua", &result)
	if result.Error != "" {
		t.Error(result.Error)
	}
	if len(result.Records) != 8 {
		t.Errorf("%d steps were recorded, want 8", len(result.Records))
	}
	for _, r := range result.Records {
		want := neovimRun(t, r.Run)
		var got, marks, ranges []string
		for _, d := range r.Shown {
			if d.Source != "golyze" {
				t.Errorf("%s: a diagnostic of %q", r.Step, d.Source)
			}
			got = append(got, fmt.Sprintf("%s:%d:%d: %d: %s (%s)", d.File, d.Line, d.Col, d.Severity, d.Message, d.Code))
			if d.EndLine != d.Line || d.EndCol <= d.Col {
				t.Errorf("%s: %s:%d:%d ends at %d:%d", r.Step, d.File, d.Line, d.Col, d.EndLine, d.EndCol)
			}
			// Neovim underlines only what it has loaded.
			if slices.Contains(r.Loaded, d.File) {
				ranges = append(ranges, d.place())
			}
		}
		for _, m := range r.Marks {
			marks = append(marks, m.place())
		}
		slices.Sort(got)
		slices.Sort(marks)
		slices.Sort(ranges)
		if len(want) == 0 || len(ranges) == 0 {
			t.Errorf("%s: nothing to compare", r.Step)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: Neovim shows\n%s\nand golyze run\n%s", r.Step, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		// The diagnostics have the positions of golyze run, so the underlines
		// that are where the diagnostics are have them too.
		if !slices.Equal(marks, ranges) {
			t.Errorf("%s: Neovim underlines\n%s\nand has diagnostics at\n%s", r.Step, strings.Join(marks, "\n"), strings.Join(ranges, "\n"))
		}
	}
}

// The configuration for a pinned golyze runs mise for the project, also when its
// path has a symbolic link, and for no other repository. It serves a new file in
// a new directory too. This mise only goes to
// the directory and runs the command.
func TestNeovimPinned(t *testing.T) {
	n := neovimSetup(t, `cmd = { "mise",`)
	log := filepath.Join(t.TempDir(), "mise.log")
	mise := "#!/bin/sh\n[ \"$1\" = -C ] && [ \"$3 $4\" = 'exec --' ] || exit 2\necho \"$2\" >>\"$TEST_MISE_LOG\"\ncd \"$2\" && shift 4 && exec \"$@\"\n"
	if err := os.WriteFile(filepath.Join(n.bin, "mise"), []byte(mise), 0o755); err != nil {
		t.Fatal(err)
	}
	src, code := filepath.Join(n.home, "src"), filepath.Join(n.home, "code")
	if err := os.Rename(src, code); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(code, src); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(src, "other")
	for name, text := range lspFiles {
		put(t, map[string]string{filepath.Join(other, name): text})
	}
	t.Setenv("TEST_OTHER", other)
	t.Setenv("TEST_MISE_LOG", log)
	var result struct {
		Error                 string
		Others, Shown, Plugin int
		New                   bool
	}
	n.run(t, "testdata/neovim-pinned.lua", &result)
	if result.Error != "" {
		t.Error(result.Error)
	}
	if result.Others != 0 || result.Shown == 0 {
		t.Errorf("%d servers for another repository, want 0, and %d findings in the project, want some", result.Others, result.Shown)
	}
	if !result.New {
		t.Error("no server for a new file in a new directory")
	}
	if result.Plugin != 0 {
		t.Errorf("%d servers for a buffer that is no file, want 0", result.Plugin)
	}
	b, err := os.ReadFile(log)
	if want := filepath.Join(code, "my-project") + "\n"; err != nil || string(b) != want {
		t.Errorf("mise ran in %q, want %q (%v)", b, want, err)
	}
}

// Neovim applies the safe fixes on save with the block of the page for it, and a
// quick fix that the user chooses.
func TestNeovimFixes(t *testing.T) {
	n := neovimSetup(t, `cmd = { "golyze", "lsp" }`, "source.fixAll.golyze")
	put(t, map[string]string{
		filepath.Join(n.project, ".golyze.yaml"): "rules:\n  modernize/any: error\n  staticcheck/S1025: warning\n  local/undefined: error\n",
		filepath.Join(n.project, rulesFile):      fixFiles[rulesFile],
		filepath.Join(n.project, "a/a.go"):       "package a\n",
		filepath.Join(n.project, "b/b.go"):       "package b\n",
		filepath.Join(n.project, "c/c.go"):       "package c\n",
	})
	var result struct {
		Error             string
		Saved, Fixed, New string
		Ignored           string
		Unsaved           bool
		Messages          []string
	}
	n.run(t, "testdata/neovim-fixes.lua", &result)
	if result.Error != "" {
		t.Error(result.Error)
	}
	const text = "package a\n\nimport \"fmt\"\n\nfunc F(/* 日本語𝒳 */ x any, n string) string {\n\tprintln(n)\n\t/* é𝒳 */ return fmt.Sprintf(\"%s\", n)\n}\n"
	if result.Saved != text || result.Unsaved {
		t.Errorf("saved, with changes left %v:\n%s\nwant\n%s", result.Unsaved, result.Saved, text)
	}
	if want := strings.Replace(strings.Replace(text, "import \"fmt\"\n\n", "\n", 1), `fmt.Sprintf("%s", n)`, "n", 1); result.Fixed != want {
		t.Errorf("fixed\n%s\nwant\n%s", result.Fixed, want)
	}
	if want := strings.Replace("// Unsaved.\n"+result.Fixed, "println(n)", "println(n) //golyze:ignore local/undefined", 1); result.Ignored != want {
		t.Errorf("with a comment\n%s\nwant\n%s", result.Ignored, want)
	}
	// Later ones are about the new file, which is empty at first.
	if want := "golyze did not apply the fix of local/undefined: example.com/m/a does not type-check with it: undefined: undefined"; len(result.Messages) == 0 || result.Messages[0] != want {
		t.Errorf("messages %q, want %q first", result.Messages, want)
	}
	if result.New != "package a\n\nfunc G(x any) {}\n" {
		t.Errorf("a new file was saved as\n%s", result.New)
	}
}

type neovimRange struct {
	File, Source, Code, Message          string
	Severity, Line, Col, EndLine, EndCol int
}

func (r neovimRange) place() string {
	return fmt.Sprintf("%s:%d:%d-%d:%d", r.File, r.Line, r.Col, r.EndLine, r.EndCol)
}

type neovim struct{ nvim, init, home, project, bin string }

// neovimSetup makes the project that the page names, and an init.lua of the
// blocks of the page that contain these texts.
func neovimSetup(t *testing.T, with ...string) *neovim {
	t.Helper()
	nvim := os.Getenv("GOLYZE_TEST_NVIM")
	if nvim == "" {
		t.Skip("GOLYZE_TEST_NVIM names no Neovim")
	}
	page, err := os.ReadFile("../../docs/editors.md")
	if err != nil {
		t.Fatal(err)
	}
	var config string
	for _, text := range with {
		found := false
		for _, m := range regexp.MustCompile("(?ms)^```lua\n(.*?)^```$").FindAllStringSubmatch(string(page), -1) {
			if strings.Contains(m[1], text) {
				config, found = config+m[1], true
			}
		}
		if !found {
			t.Fatalf("docs/editors.md has no Lua block with %q", text)
		}
	}
	// Go finds its caches from HOME, which changes.
	out, err := exec.Command("go", "env", "GOCACHE", "GOMODCACHE", "GOPATH").Output()
	if err != nil {
		t.Fatal(err)
	}
	for i, value := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		t.Setenv([]string{"GOCACHE", "GOMODCACHE", "GOPATH"}[i], value)
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	n := &neovim{nvim: nvim, home: home, init: filepath.Join(home, "init.lua"), project: filepath.Join(home, "src", "my-project"), bin: filepath.Join(home, "bin")}
	put(t, map[string]string{n.init: config})
	for name, text := range lspFiles {
		put(t, map[string]string{filepath.Join(n.project, name): text})
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(n.bin, 0o755); err != nil {
		t.Fatal(err)
	}
	held := filepath.Join(home, "held")
	if err := syscall.Mkfifo(held, 0o600); err != nil {
		t.Fatal(err)
	}
	golyze := "#!/bin/sh\nexec 9<>\"$TEST_HELD\" \"$TEST_GOLYZE\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(n.bin, "golyze"), []byte(golyze), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_HELD", held)
	t.Setenv("TEST_GOLYZE", exe)
	t.Cleanup(func() { wantNobodyHolds(t, held) })
	t.Setenv("PATH", n.bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", home)
	t.Setenv("GOLYZE_CACHE", filepath.Join(home, "cache"))
	for _, name := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(name, filepath.Join(home, strings.ToLower(name)))
	}
	t.Setenv("TEST_AS_GOLYZE", "1")
	t.Setenv("TEST_PROJECT", n.project)
	return n
}

// wantNobodyHolds waits until no golyze that Neovim started, and nothing that
// one started, has the named pipe open, which they inherit.
//
// Neovim ends without waiting for its language servers, and a check can outlive
// its server. While one writes to the cache, removing the home can fail.
func wantNobodyHolds(t *testing.T, pipe string) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		// Without a reader this fails with ENXIO.
		f, err := os.OpenFile(pipe, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if errors.Is(err, syscall.ENXIO) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
		if time.Now().After(deadline) {
			t.Fatal("a golyze that Neovim started is left")
		}
	}
}

// run runs a script in Neovim, and reads the JSON that it writes.
func (n *neovim) run(t *testing.T, script string, result any) {
	t.Helper()
	script, err := filepath.Abs(script)
	if err != nil {
		t.Fatal(err)
	}
	written := filepath.Join(n.home, "result.json")
	// An error in the init.lua or the script can leave Neovim running.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, n.nvim, "--headless", "-u", n.init, "-i", "NONE", "-n", "-c", "luafile "+script)
	cmd.Dir = n.home
	cmd.Env = append(cmd.Environ(), "TEST_RESULT="+written)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s %s", n.nvim, out)
	if err != nil {
		t.Fatalf("nvim: %v", err)
	}
	b, err := os.ReadFile(written)
	if err != nil {
		t.Fatalf("nvim wrote no result: %v: %s", err, out)
	}
	if err := json.Unmarshal(b, result); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
}

// neovimRun is what Neovim is to show of the report of golyze run, which counts
// columns in bytes, as Neovim does, from 1.
func neovimRun(t *testing.T, stdout string) []string {
	t.Helper()
	var report struct {
		Issues []struct {
			Rule, Level, Text string
			Pos               struct {
				Filename     string
				Line, Column int
			}
		}
	}
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("golyze run: %v: %s", err, stdout)
	}
	var out []string
	for _, is := range report.Issues {
		if is.Rule == "golyze/typecheck" || is.Rule == "golyze/syntax" || is.Level == "shadow" {
			continue
		}
		text := strings.TrimSpace(is.Text)
		severity := map[string]int{"error": 1, "warning": 2}[is.Level]
		out = append(out, fmt.Sprintf("%s:%d:%d: %d: %s (%s)", is.Pos.Filename, is.Pos.Line-1, is.Pos.Column-1, severity, text, is.Rule))
	}
	slices.Sort(out)
	return out
}
