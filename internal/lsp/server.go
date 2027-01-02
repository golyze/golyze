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
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/fix"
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
	// Fix returns the text of files after fixes, and writes none. It ends as
	// Check does.
	Fix func(ctx context.Context, r FixRequest) (*FixResult, error)
}

// Request is one check of a module.
type Request struct {
	Dir string // the root of the module, without symbolic links and as the disk spells it
	// Edited has the text of the Go files that differ from the disk.
	Edited map[string][]byte
	// Allowed returns why no golyze may start in Dir any more with this text. It is
	// asked right before each start: a request can start several, one after the
	// other, and a directory can become a link meanwhile.
	Allowed func(edited map[string][]byte) error
	// Warn receives what the user should know before the check ends.
	Warn func(text string)
}

// FixRequest asks for the fix of a finding, or for the safe fixes of a file.
type FixRequest struct {
	Request
	File string
	// Finding is the one to fix, in File, or nil for all that have a safe fix.
	Finding *Finding
}

// FixResult is what fixes change.
type FixResult struct {
	Files []fix.File
	// Refused is why the fix of the finding is not in Files.
	Refused string
	// Notes are for the log: which safe fixes were left out, and which comments
	// the fixes delete.
	Notes string
	// Deleted are the lines of Notes about deleted comments, for the user.
	Deleted []string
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
	// Gone and Unread say which source files the check could not read after it had
	// listed them: those that were deleted meanwhile, as when the user switches to
	// another branch, and all others.
	Gone, Unread []string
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

	// Fix is config.FixSafe or config.FixSuggestion, or empty without a fix.
	Fix string

	// CanIgnore: a //golyze:ignore on the line can hide it.
	CanIgnore bool
}

// server is used by one goroutine, which runs what others send to events.
type server struct {
	Options
	events chan func()

	initialized, stopping bool
	encoding              string
	watches               bool
	// relative is whether the client watches a pattern below a base of its own,
	// which it has to for what lies outside of its workspace folders.
	relative bool
	folders  []string
	// outside are the watchers that checks wanted there, registered those of them
	// that the client was asked for, and registrations how often.
	outside       map[watcher]bool
	registered    []watcher
	registrations int
	trusted       []string
	writeErr      error
	// actions are the kinds of code actions that the client can take, and
	// snippets is whether an edit can place its cursor.
	actions  []string
	snippets bool

	docs map[string]document // Go files, by path
	// openRest are the other open files, such as go.mod.
	openRest map[string]bool
	// uris has how the client spells the files it has named.
	uris map[string]string
	// paths has the path of each open URI. It stays until the file is closed,
	// though the name on disk, which it is spelled by, can change or go.
	paths map[string]string
	// saved has the files that the editor has saved, as they were on disk before the
	// check after it. A later write of the same text is another one, since a check in
	// between can have read what was there before it.
	saved   map[string]fs.FileInfo
	modules map[string]*module
	// waiting are the modules to check again because one that they can depend
	// on changed, in the order in which they are.
	waiting []*module
	// told are the messages that are shown once.
	told map[string]bool
	// fixing are the requests whose fixes are being made, by ID.
	fixing map[string]*fixing
}

// module is one that is checked.
type module struct {
	dir string
	// cancel ends the running check, and is nil when none runs. again asks for
	// another one after it.
	cancel context.CancelFunc
	again  bool
	// gone is set while a check runs because files were gone during the one before.
	gone bool
	// docs are what the last check that began knew of, and others the unsaved
	// text of other modules that the last one that ended read.
	docs, others map[string]document
	// known are all documents at the start of the check that found what files
	// holds.
	known map[string]document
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
	// reads are the files that the last check read, as reads has them.
	reads []string
	// problems are the messages about the last check.
	problems []string
}

// Serve runs a server until its client ends it, and returns the exit code.
func Serve(o Options) int {
	s := &server{
		Options: o, events: make(chan func()), encoding: utf16Encoding,
		docs: map[string]document{}, openRest: map[string]bool{}, uris: map[string]string{}, paths: map[string]string{}, saved: map[string]fs.FileInfo{}, modules: map[string]*module{}, told: map[string]bool{}, fixing: map[string]*fixing{},
		outside: map[watcher]bool{},
	}
	messages := make(chan *message)
	var unreadable error // why messages was closed, unless the client ended
	go func() {
		defer close(messages)
		in := bufio.NewReader(o.In)
		for {
			m, err := readMessage(in)
			if err != nil {
				if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
					unreadable = err
				}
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
				if unreadable != nil {
					s.log(severityError, "golyze lsp ends, because it cannot read what the editor sent: "+unreadable.Error())
				}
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

// stop ends all checks and fixes, and waits for them.
func (s *server) stop() {
	s.endChecks()
	for len(s.fixing) > 0 || slices.ContainsFunc(s.checked(), func(m *module) bool { return m.cancel != nil }) {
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
	for _, f := range s.fixing {
		f.cancel()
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
	if len(m.ID) == 0 || result == later {
		return // to a notification there is no answer
	}
	s.respond(m.ID, result, err)
}

func (s *server) respond(id json.RawMessage, result any, err error) {
	if err != nil {
		failure, ok := errors.AsType[*responseError](err)
		if !ok {
			failure = &responseError{invalidParams, err.Error()}
		}
		s.write(map[string]any{"id": id, "error": failure})
		return
	}
	s.write(map[string]any{"id": id, "result": result})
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
		if m.Method == "textDocument/didOpen" {
			delete(s.paths, p.TextDocument.URI)
			// A file that was renamed can be opened by its new name while it is
			// still open by the old one.
			s.respell()
		}
		path := s.pathFor(p.TextDocument.URI)
		if path == "" {
			return nil, nil
		}
		switch m.Method {
		case "textDocument/didOpen":
			s.paths[p.TextDocument.URI] = path
			s.named(path, p.TextDocument.URI)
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
			// After a rename, the file can be open by its new name already, which
			// closing the old one leaves open.
			if doc, open := s.docs[path]; !open || doc.uri == p.TextDocument.URI || s.paths[doc.uri] != path {
				s.closed(path)
			}
			delete(s.paths, p.TextDocument.URI)
		}
		s.endOutdated()
	case "workspace/didChangeWatchedFiles":
		var p watchedFilesParams
		if err := json.Unmarshal(m.Params, &p); err != nil {
			return nil, err
		}
		s.changedOnDisk(p)
	case "textDocument/codeAction":
		return s.codeActions(m)
	case "codeAction/resolve":
		return s.resolve(m)
	case "$/cancelRequest":
		var p struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal(m.Params, &p); err != nil {
			return nil, err
		}
		if f := s.fixing[string(p.ID)]; f != nil {
			f.cancel()
		}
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
	s.relative, s.folders = p.Capabilities.Workspace.DidChangeWatchedFiles.RelativePatternSupport, foldersOf(p)
	s.snippets = p.Capabilities.Workspace.WorkspaceEdit.SnippetEditSupport
	if slices.Contains(p.Capabilities.General.PositionEncodings, utf8Encoding) {
		s.encoding = utf8Encoding
	}
	capabilities := map[string]any{
		"positionEncoding": s.encoding,
		"textDocumentSync": map[string]any{"openClose": true, "change": syncFull, "save": true},
	}
	if s.actions = actionsFor(p); len(s.actions) > 0 {
		capabilities["codeActionProvider"] = map[string]any{"codeActionKinds": s.actions, "resolveProvider": slices.Contains(s.actions, quickFix)}
	}
	return map[string]any{
		"capabilities": capabilities,
		"serverInfo":   map[string]any{"name": "golyze", "version": s.Version},
	}, nil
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
		sh.edited, sh.lines = nil, nil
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
	s.moveShown(m, path)
	text := s.docs[path].text
	if last, ok := m.docs[path]; ok && !bytes.Equal(last.text, text) && onDisk(path, text) {
		s.moduleChanged(m.dir)
		s.check(m)
	}
}

// moveShown sends the findings of an edited file again when the edit moves one,
// since a result placed before the edit can reach the editor after it made it,
// or removes the line of one, since the editor would keep its underline on a
// neighboring line. A rewrite in place sends nothing, so the underline stays
// while the line is typed.
func (s *server) moveShown(m *module, path string) {
	sh, ok := m.files[path]
	if !ok || len(sh.diagnostics) == 0 && sh.placed == nil {
		return
	}
	text := s.docs[path].text
	now := movedTo(sh, s.docs[path])
	lines, left := followEdit(sh, text)
	if moves(sh.diagnostics, now.diagnostics) || left {
		now.edited, now.lines = nil, nil
		s.publish(path, now)
		m.files[path] = now
		return
	}
	sh.edited, sh.lines = text, lines
	m.files[path] = sh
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
	if info, err := os.Stat(path); err == nil {
		s.saved[path] = info
	}
	own := s.moduleOf(path)
	s.adopt(path)
	if root := codeOf(path); root != "" {
		s.moduleChanged(root)
	}
	concerns := changes(path, readers())
	for _, m := range s.modules {
		if m == own || concerns(m.dir) {
			s.check(m)
		}
	}
}

func (s *server) closed(path string) {
	delete(s.openRest, path)
	_, open := s.docs[path]
	delete(s.docs, path)
	m, outdated := s.modules[load.ModuleRoot(filepath.Dir(path))], false
	if open && m != nil {
		// Modules that depend on this one can have read text that is gone now.
		if s.wasRead(path) {
			s.moduleChanged(m.dir)
		}
		// The findings can be about a text that is gone now, also when the editor
		// went back to the one on disk after the check. They can also be placed in
		// a text that was edited while the check ran.
		last, ok := m.docs[path]
		sh, shows := m.files[path]
		outdated = !ok || !onDisk(path, last.text) || shows && sh.base != nil && !onDisk(path, sh.base)
	}
	s.showAgain(path)
	if outdated {
		s.check(m)
	}
}

// showAgain sends the findings of a closed file, placed in the text on disk.
// Neovim drops them with the buffer, and a check does not send what it has sent.
func (s *server) showAgain(path string) {
	// Not only that of its directory: a go.mod can have come or gone since the check.
	for _, m := range s.modules {
		sh, ok := m.files[path]
		if !ok {
			continue
		}
		had := len(sh.diagnostics) > 0
		if !onDisk(path, sh.base) {
			text, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			sh = movedTo(sh, document{text: text})
		}
		sh.version, sh.edited, sh.lines = nil, nil, nil
		// Other editors keep what they show, so an empty list is sent too.
		if had || len(sh.diagnostics) > 0 {
			s.publish(path, sh)
		}
		m.files[path] = sh
	}
}

func (s *server) changedOnDisk(p watchedFilesParams) {
	var changed []func(string) bool
	reads := readers()
	for _, c := range p.Changes {
		path := pathOf(c.URI)
		if path == "" {
			continue
		}
		if was, ok := s.saved[path]; ok {
			if info, err := os.Stat(path); err == nil && os.SameFile(info, was) && info.ModTime().Equal(was.ModTime()) && info.Size() == was.Size() {
				continue // the check after the save has read it
			}
			delete(s.saved, path)
		}
		for _, file := range s.affected(path) {
			s.adopt(file)
			if root := codeOf(file); root != "" {
				s.moduleChanged(root)
			}
			changed = append(changed, changes(file, reads))
		}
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
				s.warn(fmt.Sprintf("golyze does not check %s, since that can run code of the repository. If you trust it, add %q to the list `trusted` in the initializationOptions of golyze.", dir, dir))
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

// named notes how the client spells a file that it opens. Findings under a name
// of another spelling, which the client takes for another file, are cleared.
func (s *server) named(path, uri string) {
	shows := func(m *module) bool { return len(m.files[path].diagnostics) > 0 }
	// Not the URIs: they can differ in how they are escaped, too.
	if pathOf(s.uriFor(path)) != pathOf(uri) && slices.ContainsFunc(s.checked(), shows) {
		s.publish(path, shown{diagnostics: []diagnostic{}})
	}
	s.uris[path] = uri
}

// pathFor returns the path of the file that a URI of the client names, or "".
func (s *server) pathFor(uri string) string {
	if path, open := s.paths[uri]; open {
		return path
	}
	if path := pathOf(uri); path != "" {
		return spelled(path)
	}
	return ""
}

// uriFor names a file as the client does.
func (s *server) uriFor(path string) string {
	if uri, ok := s.uris[path]; ok {
		return uri
	}
	return uriOf(path)
}

// publish sends the findings of a file.
func (s *server) publish(path string, sh shown) {
	params := map[string]any{"uri": s.uriFor(path), "diagnostics": sh.diagnostics}
	if sh.version != nil {
		params["version"] = *sh.version
	}
	s.notify("textDocument/publishDiagnostics", params)
}

// warn shows a message to the user.
func (s *server) warn(text string) {
	s.notify("window/showMessage", map[string]any{"type": severityWarning, "message": text})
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
