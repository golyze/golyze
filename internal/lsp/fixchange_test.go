package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/textproto"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/fix"
)

// reply is a message of the server, with the result that message leaves out.
type reply struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *responseError  `json:"error"`
}

// fixServer is a server whose fixes last until the test lets them end.
type fixServer struct {
	t       *testing.T
	dir     string
	in      io.Writer
	out     chan *reply
	runs    chan FixRequest
	release chan []string // the files that the run changes
	id      int
	// deleted goes with the result of every run, also of an ended one.
	deleted []string
}

const (
	fileA = "package m\n\nvar A int\n"
	fileB = "package m\n\nvar B int\n"
)

func startFixServer(t *testing.T, deleted ...string) *fixServer {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"go.mod": "module m\n", ".golyze.yaml": "rules: {}\n", "a.go": fileA, "b.go": fileB} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := &fixServer{t: t, dir: dir, runs: make(chan FixRequest, 100), release: make(chan []string), deleted: deleted}
	s.serve(Options{
		Check: func(context.Context, Request) (*Result, error) {
			return &Result{Findings: []Finding{{File: filepath.Join(dir, "a.go"), Line: 3, Column: 5, Level: "error", Rule: "r", Message: "m", Fix: "safe"}}}, nil
		},
		Fix: func(ctx context.Context, r FixRequest) (*FixResult, error) {
			read := func(name string) []byte {
				path := filepath.Join(r.Dir, name)
				if text := r.Edited[path]; text != nil {
					return text
				}
				text, _ := os.ReadFile(path)
				return text
			}
			texts := map[string][]byte{"a.go": read("a.go"), "b.go": read("b.go")}
			s.runs <- r
			select {
			case <-ctx.Done():
				return &FixResult{Deleted: s.deleted}, ctx.Err()
			case names := <-s.release:
				res := &FixResult{Deleted: s.deleted}
				for _, name := range names {
					before := texts[name]
					res.Files = append(res.Files, fix.File{Name: filepath.Join(r.Dir, name), Before: before, After: append(slices.Clone(before), "// fixed\n"...)})
				}
				return res, nil
			}
		},
	})
	for name, text := range map[string]string{"a.go": fileA, "b.go": fileB} {
		s.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": s.uri(name), "version": 1, "text": text}})
	}
	s.next(func(m *reply) bool { return m.Method == "textDocument/publishDiagnostics" })
	return s
}

// serve runs a server with these checks and fixes, in which dir is trusted.
func (s *fixServer) serve(o Options) {
	t := s.t
	t.Helper()
	s.out = make(chan *reply, 100)
	in, send := io.Pipe()
	receive, out := io.Pipe()
	s.in, o.In, o.Out = send, in, out
	done := make(chan struct{})
	go func() {
		defer close(done)
		Serve(o)
		_ = out.Close()
	}()
	go func() {
		defer close(s.out)
		r := bufio.NewReader(receive)
		for {
			header, err := textproto.NewReader(r).ReadMIMEHeader()
			if err != nil {
				return
			}
			n, err := strconv.Atoi(header.Get("Content-Length"))
			if err != nil {
				return
			}
			body := make([]byte, n)
			m := &reply{}
			if _, err := io.ReadFull(r, body); err != nil || json.Unmarshal(body, m) != nil {
				return
			}
			s.out <- m
		}
	}()
	t.Cleanup(func() {
		_ = send.Close()
		<-done
	})
	s.request("initialize", map[string]any{
		"initializationOptions": map[string]any{"trusted": []string{s.dir}},
		"capabilities": map[string]any{"textDocument": map[string]any{"codeAction": map[string]any{
			"codeActionLiteralSupport": map[string]any{}, "dataSupport": true, "resolveSupport": map[string]any{"properties": []string{"edit"}},
		}}},
	})
	s.response()
}

func (s *fixServer) uri(name string) string { return uriOf(filepath.Join(s.dir, name)) }

func (s *fixServer) send(fields map[string]any) {
	s.t.Helper()
	if err := writeMessage(s.in, fields); err != nil {
		s.t.Fatal(err)
	}
}

func (s *fixServer) notify(method string, params any) {
	s.send(map[string]any{"method": method, "params": params})
}

func (s *fixServer) request(method string, params any) {
	s.id++
	s.send(map[string]any{"id": s.id, "method": method, "params": params})
}

func (s *fixServer) edits(name, text string) {
	s.notify("textDocument/didChange", map[string]any{
		"textDocument": map[string]any{"uri": s.uri(name), "version": 2}, "contentChanges": []any{map[string]any{"text": text}},
	})
}

func (s *fixServer) fixAll() {
	s.request("textDocument/codeAction", map[string]any{
		"textDocument": map[string]any{"uri": s.uri("a.go")}, "context": map[string]any{"only": []string{fixAll}},
	})
}

func (s *fixServer) next(is func(*reply) bool) *reply {
	s.t.Helper()
	for {
		select {
		case m, ok := <-s.out:
			if !ok {
				s.t.Fatal("the server ended")
			}
			if is(m) {
				return m
			}
		case <-time.After(10 * time.Second):
			s.t.Fatal("no message")
		}
	}
}

// response returns the response to a request, which has no method.
func (s *fixServer) response() *reply {
	s.t.Helper()
	return s.next(func(m *reply) bool { return m.Method == "" })
}

func (s *fixServer) run() FixRequest {
	s.t.Helper()
	select {
	case r := <-s.runs:
		return r
	case <-time.After(10 * time.Second):
		s.t.Fatal("no run")
		return FixRequest{}
	}
}

// A client that saves several files sends the change of one while it waits for
// the fixes of another.
func TestFixesAfterAChangeOfAnotherFile(t *testing.T) {
	s := startFixServer(t)
	s.fixAll()
	s.run()
	changed := fileB + "// x\n"
	s.edits("b.go", changed)
	// Made again, from the new text.
	if got := string(s.run().Edited[filepath.Join(s.dir, "b.go")]); got != changed {
		t.Errorf("the second run reads %q of b.go", got)
	}
	// And again, also when the change is undone meanwhile.
	s.edits("b.go", fileB)
	s.run()
	s.release <- []string{"a.go"}
	m := s.response()
	if m.Error != nil || !strings.Contains(string(m.Result), `// fixed`) {
		t.Errorf("%s, %+v", m.Result, m.Error)
	}
}

// The client may ask again after a change of the file itself, or of another one
// that the fixes would edit.
func TestNoFixesAfterAChangeOfAnEditedFile(t *testing.T) {
	s := startFixServer(t)
	s.fixAll()
	s.run()
	s.edits("a.go", fileA+"// x\n")
	if m := s.response(); m.Error == nil || m.Error.Code != contentModified {
		t.Errorf("after a change of the file: %s, %+v", m.Result, m.Error)
	}
	s.edits("a.go", fileA)

	s.fixAll()
	s.run()
	s.edits("b.go", fileB+"// x\n")
	s.run()
	s.release <- []string{"a.go", "b.go"}
	if m := s.response(); m.Error == nil || m.Error.Code != contentModified {
		t.Errorf("after a change of an edited file: %s, %+v", m.Result, m.Error)
	}
	s.edits("b.go", fileB)

	// The client has no text of a closed file to compare the edit with.
	s.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": s.uri("b.go")}})
	s.fixAll()
	s.run()
	if err := os.WriteFile(filepath.Join(s.dir, "b.go"), []byte("// x\n"+fileB), 0o644); err != nil {
		t.Fatal(err)
	}
	s.release <- []string{"a.go", "b.go"}
	if m := s.response(); m.Error == nil || m.Error.Code != contentModified {
		t.Errorf("after a change of a closed file on disk: %s, %+v", m.Result, m.Error)
	}
}

func TestQuickFixesListedWithFixAll(t *testing.T) {
	s := startFixServer(t)
	at := map[string]any{"line": 2, "character": 4}
	ask := func() {
		s.request("textDocument/codeAction", map[string]any{
			"textDocument": map[string]any{"uri": s.uri("a.go")}, "range": map[string]any{"start": at, "end": at},
			"context": map[string]any{"only": []string{quickFix, fixAll}},
		})
		s.run()
	}
	kinds := func() []string {
		m := s.response()
		var actions []codeAction
		if err := json.Unmarshal(m.Result, &actions); err != nil {
			t.Fatalf("%s, %+v", m.Result, m.Error)
		}
		var out []string
		for _, a := range actions {
			out = append(out, a.Kind)
		}
		return out
	}
	ask()
	s.release <- []string{"a.go"}
	if got, want := kinds(), []string{quickFix, fixAll}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
	// No quick fix is offered once a file that the check read has another text.
	ask()
	s.edits("b.go", fileB+"// x\n")
	s.run()
	s.release <- []string{"a.go"}
	if got, want := kinds(), []string{fixAll}; !slices.Equal(got, want) {
		t.Errorf("after a change of another file: %q, want %q", got, want)
	}
}

func TestFixesOfAFileClosedMeanwhile(t *testing.T) {
	s := startFixServer(t)
	s.fixAll()
	s.run()
	s.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": s.uri("a.go")}})
	s.release <- []string{"a.go"}
	if m := s.response(); m.Error != nil || !strings.Contains(string(m.Result), `// fixed`) {
		t.Errorf("%s, %+v", m.Result, m.Error)
	}
}

func TestCancelFixesThatAreMadeAgain(t *testing.T) {
	s := startFixServer(t)
	s.fixAll()
	id := s.id
	s.run()
	s.edits("b.go", fileB+"// x\n")
	s.run()
	s.notify("$/cancelRequest", map[string]any{"id": id})
	if m := s.response(); m.Error == nil || m.Error.Code != requestCancelled {
		t.Errorf("%s, %+v", m.Result, m.Error)
	}
}

func TestQuickFixAfterAChangeOfAnotherFile(t *testing.T) {
	s := startFixServer(t)
	s.request("codeAction/resolve", map[string]any{"title": "Fix r", "data": Finding{
		File: filepath.Join(s.dir, "a.go"), Line: 3, Column: 5, Level: "error", Rule: "r", Message: "m", Fix: "safe",
	}})
	s.run()
	s.edits("b.go", fileB+"// x\n")
	s.run()
	s.release <- []string{"a.go"}
	if m := s.response(); m.Error != nil || !strings.Contains(string(m.Result), `// fixed`) {
		t.Errorf("%s, %+v", m.Result, m.Error)
	}
}
