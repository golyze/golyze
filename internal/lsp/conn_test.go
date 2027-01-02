package lsp

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"
)

// The server cannot tell where the message after an unreadable one starts, so it
// ends, and says why.
func TestUnreadableMessage(t *testing.T) {
	for _, tt := range []struct{ name, input, want string }{
		{"larger than memory", "Content-Length: 9223372036854775807\r\n\r\n", `the Content-Length \"9223372036854775807\"`},
		{"larger than an integer", "Content-Length: 99999999999999999999\r\n\r\n", `the Content-Length \"99999999999999999999\"`},
		{"over the limit", "Content-Length: 2147483648\r\n\r\n", `the Content-Length \"2147483648\"`},
		{"negative", "Content-Length: -1\r\n\r\n", `the Content-Length \"-1\"`},
		{"no number", "Content-Length: many\r\n\r\n", `the Content-Length \"many\"`},
		{"no length", "Content-Type: x\r\n\r\n", `the Content-Length \"\"`},
		{"no header", "hello\r\n\r\n", "malformed MIME header"},
		{"no JSON", "Content-Length: 5\r\n\r\nhello", "not one of JSON-RPC"},
		{"the end of the input", "", ""},
		{"the end in a message", "Content-Length: 5\r\n\r\nhe", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			if code := Serve(Options{In: strings.NewReader(tt.input), Out: &out}); code != 1 {
				t.Errorf("exit code %d, want 1", code)
			}
			if got := out.String(); tt.want == "" && got != "" || !strings.Contains(got, tt.want) {
				t.Errorf("the server sent %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLengthAloneTakesNoMemory(t *testing.T) {
	const length = 1 << 30
	in := bufio.NewReader(strings.NewReader(fmt.Sprintf("Content-Length: %d\r\n\r\n{}", length)))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := readMessage(in)
	runtime.ReadMemStats(&after)
	if took := after.TotalAlloc - before.TotalAlloc; !errors.Is(err, io.EOF) || took > length/16 {
		t.Errorf("took %d bytes for a message that did not arrive, with the error %v", took, err)
	}
}
