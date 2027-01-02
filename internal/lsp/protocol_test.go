package lsp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Editors drop a message without its version, and act on the codes of errors.
func TestAnswersOfTheProtocol(t *testing.T) {
	var in, out bytes.Buffer
	for i, method := range []string{"textDocument/hover", "initialize", "textDocument/hover", "shutdown", "textDocument/codeAction"} {
		if err := writeMessage(&in, map[string]any{"id": i, "method": method, "params": map[string]any{}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeMessage(&in, map[string]any{"method": "exit"}); err != nil {
		t.Fatal(err)
	}
	if code := Serve(Options{In: &in, Out: &out}); code != 0 {
		t.Errorf("exit code %d after a shutdown", code)
	}
	var got []string
	for r := bufio.NewReader(&out); ; {
		var n int
		if _, err := fmt.Fscanf(r, "Content-Length: %d\r\n\r\n", &n); err != nil {
			break
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(r, body); err != nil {
			t.Fatal(err)
		}
		var m struct {
			Version string `json:"jsonrpc"`
			ID      *int   `json:"id"`
			Error   struct {
				Code int `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &m); err != nil || m.Version != "2.0" {
			t.Errorf("no message of JSON-RPC 2.0: %s", body)
		}
		if m.ID != nil {
			got = append(got, fmt.Sprintf("%d: %d", *m.ID, m.Error.Code))
		}
	}
	// The codes are those of the specification.
	if want := []string{"0: -32002", "1: 0", "2: -32601", "3: 0", "4: -32600"}; !slices.Equal(got, want) {
		t.Errorf("error codes by request: %q, want %q", got, want)
	}
}

// An editor that is killed closes the input of the server and says nothing.
func TestEndOfTheInputEndsACheck(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"go.mod": "module m\n", ".golyze.yaml": "rules: {}\n", "a.go": fileA} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	in, editor := io.Pipe()
	started, ended := make(chan struct{}, 10), make(chan int, 1)
	go func() {
		ended <- Serve(Options{In: in, Out: io.Discard, Check: func(ctx context.Context, _ Request) (*Result, error) {
			started <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		}})
	}()
	for _, m := range []map[string]any{
		{"id": 1, "method": "initialize", "params": map[string]any{"initializationOptions": map[string]any{"trusted": []string{dir}}}},
		{"method": "textDocument/didOpen", "params": map[string]any{"textDocument": map[string]any{"uri": uriOf(filepath.Join(dir, "a.go")), "version": 1, "text": fileA}}},
	} {
		if err := writeMessage(editor, m); err != nil {
			t.Fatal(err)
		}
	}
	const limit = 10 * time.Second
	select {
	case <-started:
	case <-time.After(limit):
		t.Fatal("no check started")
	}
	_ = editor.Close()
	select {
	case code := <-ended:
		if code != 1 {
			t.Errorf("exit code %d without a shutdown", code)
		}
	case <-time.After(limit):
		t.Error("the server waits for a check that nobody needs")
	}
}
