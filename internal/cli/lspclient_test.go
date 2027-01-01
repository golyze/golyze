package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

// editor is a client of golyze lsp: it has files open, and keeps what the server
// shows.
type editor struct {
	t     *testing.T
	cmd   *exec.Cmd
	in    io.WriteCloser
	inbox chan editorMessage
	log   bytes.Buffer // of the process

	utf8     bool
	id       int
	files    map[string][]editorFinding
	sent     map[string]int // how often the findings of a file came
	open     map[string]int // the versions of the open files
	messages []string       // to the user
	// checks is the number of finished ones, and running has the modules with one,
	// which the log tells.
	checks  int
	running map[string]bool
	logged  []string
	asked   []string            // the methods of the server's requests
	ran     map[string][]string // the results of runsOn, by the files it ran on
}

type editorFinding struct {
	Range struct {
		Start, End struct{ Line, Character int }
	}
	Severity      int
	Code, Message string
}

type editorMessage struct {
	ID     json.RawMessage
	Method string
	Params struct {
		URI         string
		Version     *int
		Diagnostics []editorFinding
		Message     string
	}
	Result json.RawMessage
	Error  *struct{ Message string }
}

// startEditor starts a server that trusts these directories. Without bin, it
// is this test binary.
func startEditor(t *testing.T, bin string, utf8 bool, trusted ...string) *editor {
	t.Helper()
	return startEditorWith(t, bin, utf8, map[string]any{}, trusted...)
}

// startEditorWith is startEditor for one with a workspaceEdit capability.
func startEditorWith(t *testing.T, bin string, utf8 bool, edits map[string]any, trusted ...string) *editor {
	t.Helper()
	e := &editor{t: t, utf8: utf8, inbox: make(chan editorMessage, 1000), files: map[string][]editorFinding{}, sent: map[string]int{}, open: map[string]int{}, running: map[string]bool{}, ran: map[string][]string{}}
	if bin == "" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		bin = exe
	}
	e.cmd = exec.Command(bin, "lsp")
	e.cmd.Env = append(e.cmd.Environ(), "TEST_AS_GOLYZE=1")
	e.cmd.Stderr = &e.log
	e.cmd.WaitDelay = time.Second
	var err error
	if e.in, err = e.cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	out, err := e.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := e.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = e.cmd.Process.Kill()
		_ = e.cmd.Wait()
	})
	go func() {
		defer close(e.inbox)
		r := bufio.NewReader(out)
		for {
			var n int
			if _, err := fmt.Fscanf(r, "Content-Length: %d\r\n\r\n", &n); err != nil {
				return
			}
			b := make([]byte, n)
			if _, err := io.ReadFull(r, b); err != nil {
				return
			}
			var m editorMessage
			if err := json.Unmarshal(b, &m); err != nil {
				t.Errorf("the server sent %s: %v", b, err)
				return
			}
			e.inbox <- m
		}
	}()
	encodings := []string{"utf-16"}
	if utf8 {
		encodings = []string{"utf-16", "utf-8"}
	}
	e.request("initialize", map[string]any{
		"capabilities": map[string]any{
			"general": map[string]any{"positionEncodings": encodings},
			"workspace": map[string]any{
				"didChangeWatchedFiles": map[string]any{"dynamicRegistration": true},
				"workspaceEdit":         edits,
			},
			"textDocument": map[string]any{"codeAction": map[string]any{
				"codeActionLiteralSupport": map[string]any{}, "dataSupport": true, "resolveSupport": map[string]any{"properties": []string{"edit"}},
			}},
		},
		"initializationOptions": map[string]any{"trusted": trusted},
	})
	e.notify("initialized", map[string]any{})
	return e
}

func (e *editor) send(fields map[string]any) {
	e.t.Helper()
	fields["jsonrpc"] = "2.0"
	b, err := json.Marshal(fields)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := fmt.Fprintf(e.in, "Content-Length: %d\r\n\r\n%s", len(b), b); err != nil {
		e.t.Fatalf("%v: %s", err, e.log.String())
	}
}

func (e *editor) notify(method string, params any) {
	e.t.Helper()
	e.send(map[string]any{"method": method, "params": params})
}

// request sends a request and reads all up to its answer.
func (e *editor) request(method string, params any) editorMessage {
	e.t.Helper()
	e.id++
	id := fmt.Sprint(e.id)
	e.send(map[string]any{"id": e.id, "method": method, "params": params})
	for {
		if m := e.receive(); m.Method == "" && string(m.ID) == id {
			return m
		}
	}
}

func (e *editor) receive() editorMessage {
	e.t.Helper()
	select {
	case m, ok := <-e.inbox:
		if !ok {
			_ = e.cmd.Wait()
			e.t.Fatalf("the server ended: %s", e.log.String())
		}
		switch m.Method {
		case "textDocument/publishDiagnostics":
			u, err := url.Parse(m.Params.URI)
			if err != nil {
				e.t.Fatal(err)
			}
			if m.Params.Diagnostics == nil {
				e.t.Errorf("%s has no list of findings", u.Path)
			}
			e.sent[u.Path]++
			e.files[u.Path] = m.Params.Diagnostics
		case "window/showMessage":
			e.messages = append(e.messages, m.Params.Message)
		case "window/logMessage":
			e.logged = append(e.logged, m.Params.Message)
			if was := regexp.MustCompile(`^golyze (is checking|checked|could not check|checks nothing in) ([^ :]+)`).FindStringSubmatch(m.Params.Message); was == nil {
				break
			} else if was[1] == "is checking" {
				e.running[was[2]] = true
			} else {
				delete(e.running, was[2])
				e.checks++
			}
		default:
			if m.Method != "" {
				e.asked = append(e.asked, m.Method)
			}
		}
		return m
	case <-time.After(3 * time.Minute):
		e.t.Fatalf("the server sent nothing: %s", e.log.String())
	}
	return editorMessage{}
}

// settle waits until the server has read all that was sent, and no check runs.
func (e *editor) settle() {
	e.t.Helper()
	// What a check changes comes after its line in the log, and so does the
	// start of one that follows it.
	for e.request("golyze/none", nil); len(e.running) > 0; e.request("golyze/none", nil) {
		for len(e.running) > 0 {
			e.receive()
		}
	}
}

func uri(path string) string { return (&url.URL{Scheme: "file", Path: path}).String() }

func (e *editor) document(path string) map[string]any {
	return map[string]any{"uri": uri(path), "version": e.open[path]}
}

func (e *editor) opens(path, text string) {
	e.t.Helper()
	e.open[path] = 1
	doc := e.document(path)
	doc["text"], doc["languageId"] = text, "go"
	e.notify("textDocument/didOpen", map[string]any{"textDocument": doc})
}

// edits changes the text of a file, which it opens before.
func (e *editor) edits(path, text string) {
	e.t.Helper()
	if e.open[path] == 0 {
		b, _ := os.ReadFile(path)
		e.opens(path, string(b))
	}
	e.open[path]++
	e.notify("textDocument/didChange", map[string]any{"textDocument": e.document(path), "contentChanges": []any{map[string]any{"text": text}}})
}

func (e *editor) saves(path, text string) {
	e.t.Helper()
	e.edits(path, text)
	put(e.t, map[string]string{path: text})
	e.notify("textDocument/didSave", map[string]any{"textDocument": e.document(path)})
}

func (e *editor) sees(paths ...string) {
	e.t.Helper()
	var changes []any
	for _, path := range paths {
		changes = append(changes, map[string]any{"uri": uri(path), "type": 2})
	}
	e.notify("workspace/didChangeWatchedFiles", map[string]any{"changes": changes})
}

// quit ends the server as an editor does.
func (e *editor) quit() {
	e.t.Helper()
	e.request("shutdown", nil)
	e.notify("exit", nil)
	for range e.inbox {
	}
	if err := e.cmd.Wait(); err != nil {
		e.t.Errorf("the server ended with %v: %s", err, e.log.String())
	}
}

// shows is what the editor has, a line for each finding.
func (e *editor) shows() []string {
	var out []string
	for path, findings := range e.files {
		for _, f := range findings {
			level := map[int]string{1: "error", 2: "warning"}[f.Severity]
			out = append(out, fmt.Sprintf("%s:%d:%d: %s: %s (%s)", path, f.Range.Start.Line+1, f.Range.Start.Character, level, f.Message, f.Code))
		}
	}
	slices.Sort(out)
	return out
}

// wantRun compares what the editor shows with golyze run on a copy of the
// module where the text of the unsaved files is saved.
func (e *editor) wantRun(dir string, unsaved map[string]string) {
	e.t.Helper()
	want := e.runsOn(dir, unsaved)
	if got := e.shows(); !slices.Equal(got, want) {
		e.t.Errorf("the editor shows\n%s\nand golyze run\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func (e *editor) runsOn(dir string, unsaved map[string]string, in ...string) []string {
	e.t.Helper()
	saved := savedCopy(e.t, dir, unsaved)
	key := filesIn(e.t, saved) + strings.Join(in, "\x00")
	if out, ok := e.ran[key]; ok {
		return slices.Clone(out)
	}
	cmd := exec.Command(e.cmd.Path, "run", "--no-cache", "--format", "json")
	cmd.Dir = filepath.Join(append([]string{saved}, in...)...)
	cmd.Env = append(cmd.Environ(), "TEST_AS_GOLYZE=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, _ := cmd.Output()
	var report struct {
		Issues []struct {
			Rule, Level, Text string
			Pos               struct {
				Filename     string
				Line, Column int
			}
		}
	}
	if err := json.Unmarshal(b, &report); err != nil {
		e.t.Fatalf("golyze run: %v: %s%s", err, b, stderr.String())
	}
	texts := map[string][]string{}
	var out []string
	for _, is := range report.Issues {
		if is.Rule == "golyze/typecheck" || is.Rule == "golyze/syntax" || is.Level == "shadow" {
			continue
		}
		at := is.Pos.Filename
		if texts[at] == nil {
			b, err := os.ReadFile(at)
			if err != nil {
				e.t.Fatal(err)
			}
			texts[at] = strings.Split(string(b), "\n")
		}
		column := is.Pos.Column - 1
		if !e.utf8 {
			column = len(utf16.Encode([]rune(texts[at][is.Pos.Line-1][:column])))
		}
		// JSON keeps the space that SA1019 ends its message with; the editor has it
		// on one line.
		text := strings.TrimSpace(is.Text)
		rel, err := filepath.Rel(saved, at)
		if err != nil {
			e.t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%s:%d:%d: %s: %s (%s)", filepath.Join(dir, rel), is.Pos.Line, column, is.Level, text, is.Rule))
	}
	slices.Sort(out)
	e.ran[key] = out
	return slices.Clone(out)
}

// filesIn has the names and texts of all files of a directory.
func filesIn(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	if err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		text, err := os.ReadFile(path)
		fmt.Fprintf(&b, "%q %q\n", strings.TrimPrefix(path, dir), text)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// savedCopy is a copy of a module where the text of the unsaved files is saved.
func savedCopy(t *testing.T, dir string, unsaved map[string]string) string {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(parent, "saved")
	if err := os.CopyFS(saved, os.DirFS(dir)); err != nil {
		t.Fatal(err)
	}
	for path, text := range unsaved {
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			t.Fatal(err)
		}
		put(t, map[string]string{filepath.Join(saved, rel): text})
	}
	return saved
}

// workingDir is the directory of the module that a test is in, without symbolic
// links.
func workingDir(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func keysOf[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
