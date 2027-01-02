package lsp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/textproto"
	"strconv"
)

// message is a request, a notification or a response of JSON-RPC. A
// notification has no ID, and a response no Method.
type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Error  *responseError  `json:"error"`
}

type responseError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *responseError) Error() string { return e.Message }

// Codes of JSON-RPC and of the protocol.
const (
	invalidRequest       = -32600
	methodNotFound       = -32601
	invalidParams        = -32602
	serverNotInitialized = -32002
	contentModified      = -32801
	requestCancelled     = -32800
)

// readMessage reads the next message of the client.
func readMessage(r *bufio.Reader) (*message, error) {
	header, err := textproto.NewReader(r).ReadMIMEHeader()
	if err != nil {
		return nil, err
	}
	// Below 2 GiB, as gopls has it: the server would wait without a word for the
	// rest of a message whose length is wrong.
	n, err := strconv.ParseInt(header.Get("Content-Length"), 10, 32)
	if err != nil || n < 0 {
		return nil, fmt.Errorf("a message has the Content-Length %q", header.Get("Content-Length"))
	}
	// A buffer of n bytes would take the memory before any of them arrives.
	var body bytes.Buffer
	if _, err := io.CopyN(&body, r, n); err != nil {
		return nil, err
	}
	var m message
	if err := json.Unmarshal(body.Bytes(), &m); err != nil {
		return nil, fmt.Errorf("a message is not one of JSON-RPC: %w", err)
	}
	return &m, nil
}

// writeMessage writes a message with these fields.
func writeMessage(w io.Writer, fields map[string]any) error {
	fields["jsonrpc"] = "2.0"
	body, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	_, err = w.Write(append(fmt.Appendf(nil, "Content-Length: %d\r\n\r\n", len(body)), body...))
	return err
}
