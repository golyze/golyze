// Package lsp is the language server behind golyze lsp: it follows the documents
// of an editor, has modules checked, and shows the findings.
package lsp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
)

// Options of a server.
type Options struct {
	// In and Out lead to the client.
	In  io.Reader
	Out io.Writer
	// Version is what the server says it is.
	Version string
	// Check lints a module. It must end soon after its context does, with every
	// process it started.
	Check func(ctx context.Context, r Request) (*Result, error)
}

// Request is one check of a module.
type Request struct {
	Dir string // the root of the module, without symbolic links
	// Edited has the text of the Go files that differ from the disk.
	Edited map[string][]byte
	// Warn receives what the user should know before the check ends.
	Warn func(text string)
}

// Result of a check.
type Result struct {
	Findings []Finding
	// Unanalyzed is the number of packages that no rule ran on, because they or
	// packages that they import do not compile.
	Unanalyzed int
	// Untyped are the files that only those packages hold, and go.mod when no
	// package was analyzed.
	Untyped []string
	// Failures say which rules failed, and in which packages.
	Failures []string
	// LeftOut are the files of Request.Edited that are in no package of the build.
	LeftOut []string
}

// OutputError is why there is no result, with what the check printed. The log
// has all of that, and the message for the user the first line.
type OutputError struct {
	Err    error
	Output string
}

func (e *OutputError) Error() string { return e.Err.Error() }
func (e *OutputError) Unwrap() error { return e.Err }

// Finding is one to show.
type Finding struct {
	File         string
	Line, Column int // in bytes, from 1
	Level, Rule  string
	Message      string

	// EndLine and EndColumn are the first byte after the finding, or zero when
	// its rule gives none.
	EndLine, EndColumn int
}

// server is used by one goroutine, which runs what others send to events.
type server struct {
	Options
	events chan func()

	initialized, stopping bool
	encoding              string
	watches               bool
	trusted               []string
	writeErr              error

	docs map[string]document // Go files, by path
	// openRest are the other open files, such as go.mod.
	openRest map[string]bool
	// uris has how the client spells the files it has named.
	uris map[string]string
	// saved has the contents of the files that the editor has just saved, and
	// that the check after it reads.
	saved   map[string][sha256.Size]byte
	modules map[string]*module
	// waiting are the modules to check again because one that they can depend
	// on changed, in the order in which they are.
	waiting []*module
	// told are the messages that are shown once.
	told map[string]bool
}

// module is one that is checked.
type module struct {
	dir string
	// cancel ends the running check, and is nil when none runs. again asks for
	// another one after it.
	cancel context.CancelFunc
	again  bool
	// docs are what the last check that began knew of, and others the unsaved
	// text of other modules that the last one that ended read.
	docs, others map[string]document
	// reading are the files of other modules that the running check was given,
	// of which it reads those of modules that it depends on.
	reading map[string]document
	// changed are the modules that have changed since a check of this one, by
	// paths without symbolic links. dependent is set while it is checked for
	// them, with the modules that it depends on in deps, and preempted when a
	// check of one of those ended it.
	changed, checking    map[string]bool
	deps                 map[string]bool
	dependent, preempted bool
	// files is what the editor has.
	files map[string]shown
	// problems are the messages about the last check.
	problems []string
}

// Serve runs a server until its client ends it, and returns the exit code.
func Serve(o Options) int {
	s := &server{
		Options: o, events: make(chan func()), encoding: utf16Encoding,
		docs: map[string]document{}, openRest: map[string]bool{}, uris: map[string]string{}, saved: map[string][sha256.Size]byte{}, modules: map[string]*module{}, told: map[string]bool{},
	}
	messages := make(chan *message)
	go func() {
		defer close(messages)
		in := bufio.NewReader(o.In)
		for {
			m, err := readMessage(in)
			if err != nil {
				return
			}
			messages <- m
			if m.Method == "exit" {
				return
			}
		}
	}()
	asked := false
	for s.writeErr == nil {
		select {
		case m, ok := <-messages:
			if !ok {
				s.stop()
				if asked {
					return 0
				}
				return 1
			}
			asked = asked || m.Method == "shutdown"
			s.handle(m)
		case event := <-s.events:
			event()
		}
		s.next()
	}
	s.stop()
	return 1
}

// stop ends all checks and waits for them.
func (s *server) stop() {
	s.endChecks()
	for slices.ContainsFunc(s.checked(), func(m *module) bool { return m.cancel != nil }) {
		(<-s.events)()
	}
}

func (s *server) endChecks() {
	s.stopping = true
	for _, m := range s.modules {
		if m.cancel != nil {
			m.cancel()
		}
	}
}

func (s *server) checked() []*module {
	out := make([]*module, 0, len(s.modules))
	for _, m := range s.modules {
		out = append(out, m)
	}
	return out
}

func (s *server) handle(m *message) {
	if m.Method == "" {
		if m.Error != nil {
			s.log(severityWarning, "the client refused a request: "+m.Error.Message)
		}
		return
	}
	result, err := s.answer(m)
	if len(m.ID) == 0 {
		return // to a notification there is no answer
	}
	if err != nil {
		failure, ok := errors.AsType[*responseError](err)
		if !ok {
			failure = &responseError{invalidParams, err.Error()}
		}
		s.write(map[string]any{"id": m.ID, "error": failure})
		return
	}
	s.write(map[string]any{"id": m.ID, "result": result})
}

func (s *server) answer(m *message) (any, error) {
	switch {
	case m.Method == "initialize":
		return s.initialize(m.Params)
	case !s.initialized:
		return nil, &responseError{serverNotInitialized, "the first request must be initialize"}
	case s.stopping:
		return nil, &responseError{invalidRequest, "the server is shutting down"}
	}
	switch m.Method {
	case "initialized":
		s.watch()
	case "shutdown":
		s.endChecks()
	case "textDocument/didOpen", "textDocument/didChange", "textDocument/didSave", "textDocument/didClose":
		var p documentParams
		if err := json.Unmarshal(m.Params, &p); err != nil {
			return nil, err
		}
		path := pathOf(p.TextDocument.URI)
		if path == "" {
			return nil, nil
		}
		s.uris[path] = p.TextDocument.URI
		switch m.Method {
		case "textDocument/didOpen":
			s.opened(path, document{p.TextDocument.URI, p.TextDocument.Version, []byte(p.TextDocument.Text)})
		case "textDocument/didChange":
			if doc, open := s.docs[path]; open && len(p.ContentChanges) > 0 {
				text := p.ContentChanges[len(p.ContentChanges)-1].Text
				s.docs[path] = document{doc.uri, p.TextDocument.Version, []byte(text)}
				s.changed(path)
			}
		case "textDocument/didSave":
			s.savedFile(path)
		case "textDocument/didClose":
			s.closed(path)
		}
	case "workspace/didChangeWatchedFiles":
		var p watchedFilesParams
		if err := json.Unmarshal(m.Params, &p); err != nil {
			return nil, err
		}
		s.changedOnDisk(p)
	default:
		return nil, &responseError{methodNotFound, "golyze does not support " + m.Method}
	}
	return nil, nil
}

func (s *server) initialize(params json.RawMessage) (any, error) {
	if s.initialized {
		return nil, &responseError{invalidRequest, "the server is initialized already"}
	}
	var p initializeParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	trusted, err := trustedDirs(p.InitializationOptions)
	if err != nil {
		return nil, err
	}
	s.initialized, s.trusted, s.watches = true, trusted, p.Capabilities.Workspace.DidChangeWatchedFiles.DynamicRegistration
	if slices.Contains(p.Capabilities.General.PositionEncodings, utf8Encoding) {
		s.encoding = utf8Encoding
	}
	return map[string]any{
		"capabilities": map[string]any{
			"positionEncoding": s.encoding,
			"textDocumentSync": map[string]any{"openClose": true, "change": syncFull, "save": true},
		},
		"serverInfo": map[string]any{"name": "golyze", "version": s.Version},
	}, nil
}

// watch asks the client to report changes on disk.
func (s *server) watch() {
	if !s.watches {
		return
	}
	var watchers []any
	for _, glob := range watched {
		watchers = append(watchers, map[string]any{"globPattern": glob})
	}
	s.write(map[string]any{"id": "watch", "method": "client/registerCapability", "params": map[string]any{
		"registrations": []any{map[string]any{
			"id": "watch", "method": "workspace/didChangeWatchedFiles", "registerOptions": map[string]any{"watchers": watchers},
		}},
	}})
}

func (s *server) opened(path string, doc document) {
	if isGo(path) {
		s.docs[path] = doc
	} else {
		s.openRest[path] = true
	}
	m := s.moduleOf(path)
	if m == nil {
		return
	}
	if sh, ok := m.files[path]; ok {
		// An editor can drop what it showed when it opens a file again.
		if sh.text == sha256.Sum256(doc.text) {
			sh.version = doc.version
			s.publish(path, sh)
		} else {
			sh.text = [sha256.Size]byte{}
		}
		m.files[path] = sh
	}
	s.check(m)
}

// changed checks a file again whose text is now the one on disk, when the last
// check read another one: an editor can load a file that changed on disk after
// it reported the change.
func (s *server) changed(path string) {
	// Undone, what a module that depends on this one read is gone.
	// Only the text of a trusted module is given to others.
	if text := s.docs[path].text; s.modules[load.ModuleRoot(filepath.Dir(path))] != nil && onDisk(path, text) && s.wasRead(path) {
		s.moduleChanged(load.ModuleRoot(filepath.Dir(path)))
	}
	m := s.modules[load.ModuleRoot(filepath.Dir(path))]
	if m == nil {
		return
	}
	text := s.docs[path].text
	if last, ok := m.docs[path]; ok && !bytes.Equal(last.text, text) && onDisk(path, text) {
		s.moduleChanged(m.dir)
		s.check(m)
	}
}

// wasRead reports whether a check of another module read text of an open file
// that the disk does not have.
func (s *server) wasRead(path string) bool {
	for _, m := range s.modules {
		if last, ok := m.others[path]; ok && !onDisk(path, last.text) {
			return true
		}
		if last, ok := m.reading[path]; ok && m.cancel != nil && !onDisk(path, last.text) {
			dir, err := filepath.EvalSymlinks(m.dir)
			of, ofErr := filepath.EvalSymlinks(load.ModuleRoot(filepath.Dir(path)))
			if err == nil && ofErr == nil && dependencies(dir, realTexts(s.docs), map[string][]string{})[of] {
				return true
			}
		}
	}
	return false
}

// adopt finds the modules of the open files after a change of a go.mod.
func (s *server) adopt(changed string) {
	if filepath.Base(changed) == "go.mod" {
		for path := range s.docs {
			s.moduleOf(path)
		}
	}
}

func (s *server) savedFile(path string) {
	delete(s.saved, path)
	if text, err := os.ReadFile(path); err == nil {
		s.saved[path] = sha256.Sum256(text)
	}
	own := s.moduleOf(path)
	s.adopt(path)
	if root := codeOf(path); root != "" {
		s.moduleChanged(root)
	}
	concerns := changes(path)
	for _, m := range s.modules {
		if m == own || concerns(m.dir) {
			s.check(m)
		}
	}
}

func (s *server) closed(path string) {
	delete(s.openRest, path)
	doc, open := s.docs[path]
	delete(s.docs, path)
	m := s.modules[load.ModuleRoot(filepath.Dir(path))]
	if !open || m == nil {
		return
	}
	// Modules that depend on this one can have read text that is gone now.
	if s.wasRead(path) {
		s.moduleChanged(m.dir)
	}
	// The findings can be about a text that is gone now, also when the editor
	// went back to the one on disk after the check.
	if last, ok := m.docs[path]; !ok || !onDisk(path, last.text) {
		s.check(m)
	} else if sh := m.files[path]; len(sh.diagnostics) > 0 && sh.text != sha256.Sum256(doc.text) {
		// The editor moved them along with edits that are gone.
		sh.version = nil
		s.publish(path, sh)
	}
}

func (s *server) changedOnDisk(p watchedFilesParams) {
	var changed []func(string) bool
	for _, c := range p.Changes {
		path := pathOf(c.URI)
		if path == "" {
			continue
		}
		if was, ok := s.saved[path]; ok {
			if text, err := os.ReadFile(path); err == nil && sha256.Sum256(text) == was {
				continue // the check after the save has read it
			}
			delete(s.saved, path)
		}
		s.adopt(path)
		if root := codeOf(path); root != "" {
			s.moduleChanged(root)
		}
		changed = append(changed, changes(path))
	}
	for _, m := range s.modules {
		if slices.ContainsFunc(changed, func(concerns func(string) bool) bool { return concerns(m.dir) }) {
			s.check(m)
		}
	}
}

// moduleOf returns the module of a file, or nil when it is not checked.
func (s *server) moduleOf(path string) *module {
	dir := load.ModuleRoot(filepath.Dir(path))
	if dir == "" {
		s.once(func() { s.log(severityInfo, path+" is in no module, so golyze does not check it") }, "no module", path)
		return nil
	}
	if m := s.modules[dir]; m != nil {
		return m
	}
	if _, ok := trusts(s.trusted, dir); !ok {
		if config.Nearest(nil).Path(filepath.Dir(path)) != "" {
			s.once(func() {
				s.show(severityWarning, fmt.Sprintf("golyze does not check %s, since that can run code of the repository. If you trust it, add %q to the list `trusted` in the initializationOptions of golyze.", dir, dir))
			}, "trust", dir)
		}
		return nil
	}
	m := &module{dir: dir, files: map[string]shown{}}
	s.modules[dir] = m
	return m
}

func (s *server) once(tell func(), about ...string) {
	if key := strings.Join(about, "\x00"); !s.told[key] {
		s.told[key] = true
		tell()
	}
}

// publish sends the findings of a file.
func (s *server) publish(path string, sh shown) {
	uri, ok := s.uris[path]
	if !ok {
		uri = uriOf(path)
	}
	params := map[string]any{"uri": uri, "diagnostics": sh.diagnostics}
	if sh.version != nil {
		params["version"] = *sh.version
	}
	s.notify("textDocument/publishDiagnostics", params)
}

func (s *server) show(kind int, text string) {
	s.notify("window/showMessage", map[string]any{"type": kind, "message": text})
}

func (s *server) log(kind int, text string) {
	s.notify("window/logMessage", map[string]any{"type": kind, "message": text})
}

func (s *server) notify(method string, params any) {
	s.write(map[string]any{"method": method, "params": params})
}

func (s *server) write(fields map[string]any) {
	if s.writeErr == nil {
		s.writeErr = writeMessage(s.Out, fields)
	}
}
