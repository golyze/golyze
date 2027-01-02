package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The client sends no changes of files here, so the check after one that lacked a file
// can only be the server's own.
func TestFilesThatCannotBeRead(t *testing.T) {
	const unread = "golyze: findings are missing, because files could not be read:\n"
	for name, test := range map[string]struct {
		results []Result
		want    []string
	}{
		"gone once":        {[]Result{{Gone: []string{"open a.go"}, Unanalyzed: 1}, {}}, nil},
		"gone twice":       {[]Result{{Gone: []string{"open a.go"}, Unanalyzed: 1}, {Gone: []string{"open b.go"}, Unanalyzed: 1}}, []string{unread + "open b.go"}},
		"unreadable":       {[]Result{{Unread: []string{"open a.go"}, Unanalyzed: 2}}, []string{unread + "open a.go"}},
		"does not compile": {[]Result{{Unanalyzed: 1}}, []string{"golyze did not analyze 1 package of DIR, because it or a package that it imports does not compile."}},
	} {
		t.Run(name, func(t *testing.T) {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			for file, text := range map[string]string{"go.mod": "module m\n", ".golyze.yaml": "rules: {}\n", "a.go": "package m\n"} {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			in, client := io.Pipe()
			server, out := io.Pipe()
			defer client.Close()
			defer server.Close()
			checks := make(chan Result, len(test.results))
			for _, r := range test.results {
				checks <- r
			}
			go Serve(Options{In: in, Out: out, Check: func(context.Context, Request) (*Result, error) {
				r := <-checks
				return &r, nil
			}})
			send := func(fields map[string]any) {
				if err := writeMessage(client, fields); err != nil {
					t.Error(err)
				}
			}
			go func() {
				send(map[string]any{"id": 1, "method": "initialize", "params": map[string]any{"initializationOptions": map[string]any{"trusted": []string{dir}}}})
				send(map[string]any{"method": "textDocument/didOpen", "params": map[string]any{"textDocument": map[string]any{"uri": uriOf(filepath.Join(dir, "a.go")), "version": 1, "text": "package m\n"}}})
			}()
			var shown []string
			for r := bufio.NewReader(server); ; {
				m, err := readMessage(r)
				if err != nil {
					t.Fatal(err)
				}
				if m.Method == "window/showMessage" {
					shown = append(shown, strings.ReplaceAll(textOf(t, m), dir, "DIR"))
				}
				if m.Method == "window/logMessage" && strings.HasPrefix(textOf(t, m), "golyze checked ") {
					// Its answer comes after all that the check says.
					go send(map[string]any{"id": 2, "method": "none"})
				}
				if string(m.ID) == "2" {
					break
				}
			}
			if !reflect.DeepEqual(shown, test.want) {
				t.Errorf("messages %q, want %q", shown, test.want)
			}
			if len(checks) > 0 {
				t.Errorf("%d checks did not run", len(checks))
			}
		})
	}
}

func textOf(t *testing.T, m *message) string {
	t.Helper()
	var p struct{ Message string }
	if err := json.Unmarshal(m.Params, &p); err != nil {
		t.Fatal(err)
	}
	return p.Message
}
