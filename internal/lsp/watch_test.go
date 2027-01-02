package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A client watches `**` below its workspace folders only, so what a check reads
// elsewhere has to be asked for.
func TestWatchOutsideOfTheWorkspace(t *testing.T) {
	t.Setenv("GOWORK", "")
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		".golyze.yaml":     "extends:\n  - ./shared/base.yaml\n  - ./later/base.yaml\n",
		"shared/base.yaml": "rules: {}\n",
		"shared/.golyze/x": "",
		"proj/go.work":     "go 1.27\n\nuse (\n\t./app\n\t../ext\n)\n",
		"proj/app/go.mod":  "module example.com/app\n\ngo 1.27\n\nreplace example.com/lib => ../../lib\n",
		"lib/go.mod":       "module example.com/lib\n\ngo 1.27\n",
		"proj/app/main.go": "package main\n",
		"ext/go.mod":       "module example.com/ext\n\ngo 1.27\n",
		"ext/sub/sub.go":   "package sub\n",
	} {
		path := filepath.Join(top, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	app := filepath.Join(top, "proj", "app")

	in, client := io.Pipe()
	server, out := io.Pipe()
	checks := make(chan struct{}, 10)
	go Serve(Options{In: in, Out: out, Check: func(context.Context, Request) (*Result, error) {
		checks <- struct{}{}
		return &Result{}, nil
	}})
	t.Cleanup(func() { client.Close() })
	registered := make(chan string, 10)
	go func() {
		r := bufio.NewReader(server)
		for {
			m, err := readMessage(r)
			if err != nil {
				return
			}
			if m.Method == "client/registerCapability" {
				registered <- string(m.Params)
			}
		}
	}()
	send := func(method string, params any) {
		t.Helper()
		fields := map[string]any{"method": method, "params": params}
		if method == "initialize" {
			fields["id"] = 1
		}
		if err := writeMessage(client, fields); err != nil {
			t.Fatal(err)
		}
	}
	receive := func(c chan string) string {
		t.Helper()
		select {
		case v := <-c:
			return v
		case <-time.After(time.Minute):
			t.Fatal("nothing was registered")
			return ""
		}
	}
	checked := func() {
		t.Helper()
		select {
		case <-checks:
		case <-time.After(time.Minute):
			t.Fatal("no check")
		}
	}

	send("initialize", map[string]any{
		"capabilities": map[string]any{"workspace": map[string]any{"didChangeWatchedFiles": map[string]any{
			"dynamicRegistration": true, "relativePatternSupport": true,
		}}},
		"workspaceFolders":      []any{map[string]any{"uri": uriOf(filepath.Join(top, "proj"))}},
		"initializationOptions": map[string]any{"trusted": []string{top}},
	})
	send("initialized", map[string]any{})
	// The workspace, by no pattern of names, which a directory would not match.
	if first := receive(registered); !strings.Contains(first, `"watchers":[{"globPattern":"**"}]`) {
		t.Errorf("asked first for %s", first)
	}
	send("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uriOf(filepath.Join(app, "main.go")), "version": 1, "text": "package main\n"}})
	var params struct {
		Registrations []struct {
			RegisterOptions struct {
				Watchers []struct {
					GlobPattern struct{ BaseURI, Pattern string }
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(receive(registered)), &params); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, w := range params.Registrations[0].RegisterOptions.Watchers {
		base := strings.TrimPrefix(pathOf(w.GlobPattern.BaseURI), top)
		got = append(got, base+" "+w.GlobPattern.Pattern)
	}
	if want := []string{" *", "/ext **", "/lib **", "/shared *", "/shared/.golyze **"}; !slices.Equal(got, want) {
		t.Errorf("asked for %q, want %q", got, want)
	}
	checked()

	// An extended file whose directory was not there is watched once it is.
	if err := os.Mkdir(filepath.Join(top, "later"), 0o755); err != nil {
		t.Fatal(err)
	}
	send("textDocument/didSave", map[string]any{"textDocument": map[string]any{"uri": uriOf(filepath.Join(app, "main.go"))}})
	if again := receive(registered); !strings.Contains(again, uriOf(filepath.Join(top, "later"))) {
		t.Errorf("asked for %s", again)
	}
	checked()

	// A directory above the module, outside of the workspace, goes away.
	if err := os.Rename(filepath.Join(top, "shared"), filepath.Join(top, "elsewhere")); err != nil {
		t.Fatal(err)
	}
	send("workspace/didChangeWatchedFiles", map[string]any{"changes": []any{map[string]any{"uri": uriOf(filepath.Join(top, "shared")), "type": 3}}})
	checked()
	// So does a package of a module that the check does not have open.
	if err := os.RemoveAll(filepath.Join(top, "ext", "sub")); err != nil {
		t.Fatal(err)
	}
	send("workspace/didChangeWatchedFiles", map[string]any{"changes": []any{map[string]any{"uri": uriOf(filepath.Join(top, ".golyze.yaml")), "type": 2}}})
	checked()
}

// An editor can have one module of a workspace open as its folder, and the module
// that a replace directive names can have no go.mod yet.
func TestReadsOfAModule(t *testing.T) {
	t.Setenv("GOWORK", "")
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"go.work":          "go 1.27\n\nuse (\n\t./app\n\t./lib\n)\n",
		"app/go.mod":       "module example.com/app\n\ngo 1.27\n\nreplace example.com/empty => ../empty\n",
		"app/.golyze.yaml": "rules: {}\n",
		"app/a.go":         "package app\n",
		"empty/README.md":  "No module yet.\n",
		"app/b.go":         "package app\n",
		"app/sub/sub.s":    "\n",
		"lib/go.mod":       "module example.com/lib\n\ngo 1.27\n",
		"lib/lib.go":       "package lib\n",
	} {
		path := filepath.Join(top, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r := readsOf(filepath.Join(top, "app"))
	var files, watchers []string
	for _, file := range r.files {
		files = append(files, strings.TrimPrefix(file, top))
	}
	for _, w := range r.watchers {
		watchers = append(watchers, strings.TrimPrefix(w.base, top)+" "+w.pattern)
	}
	slices.Sort(files)
	slices.Sort(watchers)
	if want := []string{"/app/.golyze.yaml", "/app/a.go", "/app/go.mod", "/app/sub/sub.s", "/go.work", "/lib/go.mod", "/lib/lib.go"}; !slices.Equal(files, want) {
		t.Errorf("files %q, want %q", files, want)
	}
	if want := []string{" *", "/app *", "/app **", "/empty **", "/lib **"}; !slices.Equal(watchers, want) {
		t.Errorf("watchers %q, want %q", watchers, want)
	}
}
