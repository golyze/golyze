package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/fix"
	"github.com/golyze/golyze/internal/load"
)

// Kinds of code actions.
const (
	quickFix = "quickfix"
	fixAll   = "source.fixAll.golyze"
)

// later is the result of a request that is answered after it was handled.
var later = new(int)

// errOutdated is why nothing is fixed after an edit.
var errOutdated = errors.New("the text changed since golyze checked it")

// actionsFor returns the kinds of code actions that golyze offers a client. A
// quick fix gets its edit once it is chosen, since a check has to run for it. That
// edits carry versions needs the capability documentChanges, but Neovim 0.11
// reads them without declaring it.
func actionsFor(p initializeParams) []string {
	action := p.Capabilities.TextDocument.CodeAction
	switch {
	case action.CodeActionLiteralSupport == nil:
		return nil
	case !action.DataSupport || !slices.Contains(action.ResolveSupport.Properties, "edit"):
		return []string{fixAll}
	}
	return []string{quickFix, fixAll}
}

func (s *server) codeActions(m *message) (any, error) {
	var p codeActionParams
	if err := json.Unmarshal(m.Params, &p); err != nil {
		return nil, err
	}
	actions := []codeAction{}
	path := s.pathFor(p.TextDocument.URI)
	_, open := s.docs[path]
	if !open || len(m.ID) == 0 {
		return actions, nil
	}
	in := s.moduleOf(path)
	if in == nil {
		return actions, nil
	}
	only := p.Context.Only
	// A kind stands for those below it too.
	wants := func(kind string) bool {
		return slices.Contains(s.actions, kind) && slices.ContainsFunc(only, func(k string) bool { return k == "" || strings.HasPrefix(kind+".", k+".") })
	}
	// Listed when the answer is made: waiting for the fixes of the file, another
	// one can change, and then none is offered.
	listQuickFixes := func() {
		if wants(quickFix) || len(only) == 0 && slices.Contains(s.actions, quickFix) {
			actions = append(actions, s.quickFixes(in, path, p)...)
			actions = append(actions, s.ignoreActions(in, path, p)...)
		}
	}
	// Only when it is asked for: editors ask for all at each move of the cursor,
	// and a check has to run to know what there is to fix.
	if !wants(fixAll) {
		listQuickFixes()
		return actions, nil
	}
	s.fix(m.ID, in, path, nil, func(edit *workspaceEdit, res *FixResult, err error) (any, error) {
		if errors.Is(err, errOutdated) {
			return nil, &responseError{contentModified, err.Error()}
		}
		listQuickFixes()
		switch {
		case err != nil:
			// Shown, it would come with each save. The check after it says why.
			_, details := explained(err)
			s.log(severityError, fmt.Sprintf("golyze could not fix %s: %s", path, details))
		case edit != nil:
			actions = append(actions, codeAction{Title: "Apply all safe fixes of golyze", Kind: fixAll, Edit: edit})
			s.tellDeleted(res)
		}
		if res != nil && res.Notes != "" {
			s.log(severityInfo, res.Notes)
		}
		return actions, nil
	})
	return later, nil
}

// quickFixes returns the fixes of the findings that the client asks about.
func (s *server) quickFixes(m *module, path string, p codeActionParams) []codeAction {
	var out []codeAction
	outdated := false
	for _, d := range m.files[path].diagnostics {
		if d.offer.Fix == "" || !p.touches(d) && !p.names(d) {
			continue
		}
		if len(out) == 0 {
			outdated = s.changedSince(m.dir, m.known)
		}
		if outdated {
			return nil
		}
		first, _, _ := strings.Cut(d.Message, "\n")
		a := codeAction{
			Title: fmt.Sprintf("Fix %s: %s", d.Code, first), Kind: quickFix, Diagnostics: []diagnostic{d},
			IsPreferred: d.offer.Fix == config.FixSafe, Data: &choice{Finding: d.offer},
		}
		if !a.IsPreferred {
			a.Title += " (suggestion)"
		}
		out = append(out, a)
	}
	return out
}

// resolve gives an action its edit. Without one, a client changes nothing, and
// the user is told why by a message: an error would not be shown in VS Code.
func (s *server) resolve(m *message) (any, error) {
	var chosen struct {
		Data *choice `json:"data"`
	}
	if err := json.Unmarshal(m.Params, &chosen); err != nil {
		return nil, err
	}
	action := m.Params
	if chosen.Data == nil || len(m.ID) == 0 {
		return action, nil // Neovim asks also when there is an edit
	}
	if chosen.Data.Ignore {
		return s.resolveIgnore(action, *chosen.Data)
	}
	f := &chosen.Data.Finding
	refuse := func(why string) (any, error) {
		s.warn(fmt.Sprintf("golyze did not apply the fix of %s: %s", f.Rule, why))
		return action, nil
	}
	_, open := s.docs[f.File]
	in := s.modules[load.ModuleRoot(filepath.Dir(f.File))]
	if !open || in == nil || s.changedSince(in.dir, in.known) ||
		!slices.ContainsFunc(in.files[f.File].diagnostics, func(d diagnostic) bool { return d.offer == *f }) {
		return refuse(errOutdated.Error())
	}
	s.fix(m.ID, in, f.File, f, func(edit *workspaceEdit, res *FixResult, err error) (any, error) {
		switch {
		case err != nil:
			problem, details := explained(err)
			s.log(severityError, fmt.Sprintf("golyze could not fix %s: %s", f.File, details))
			return refuse(problem)
		case edit == nil:
			return refuse(res.Refused)
		}
		if res.Notes != "" {
			s.log(severityInfo, res.Notes)
		}
		s.tellDeleted(res)
		return withEdit(action, edit)
	})
	return later, nil
}

func withEdit(action json.RawMessage, edit *workspaceEdit) (any, error) {
	var fields map[string]any
	if err := json.Unmarshal(action, &fields); err != nil {
		return nil, err
	}
	fields["edit"] = edit
	return fields, nil
}

// maxDeleted is how many deleted comments a message names, as many as a line of
// golyze run names places.
const maxDeleted = 3

// tellDeleted shows which comments the fixes of an edit delete: an editor applies
// them on a save without showing what changed, and the log is rarely open.
func (s *server) tellDeleted(res *FixResult) {
	lines := res.Deleted
	if len(lines) == 0 {
		return
	}
	if n := len(lines) - maxDeleted; n > 0 {
		lines = append(slices.Clip(lines[:maxDeleted]), fmt.Sprintf("golyze: and %d more, which the log of the language server names", n))
	}
	s.notify("window/showMessage", map[string]any{"type": severityInfo, "message": strings.Join(lines, "\n")})
}

// fixing is a request whose fixes are being made.
type fixing struct {
	cancel context.CancelFunc // of the request
	stop   context.CancelFunc // of the run for the text in known
	dir    string             // of the module
	file   string             // that the request is about
	// asked and known are the open files when the request came and when the
	// run began.
	asked, known map[string]document
	// outdated: the text of file changed since the request.
	outdated bool
}

// fix makes the fix of a finding in a file, or all safe ones without a finding,
// and answers the request with what answer returns. There is no edit when nothing
// changes.
func (s *server) fix(id json.RawMessage, m *module, path string, finding *Finding, answer func(*workspaceEdit, *FixResult, error) (any, error)) {
	ctx, cancel := context.WithCancel(context.Background())
	f := &fixing{cancel: cancel, dir: m.dir, file: path}
	s.fixing[string(id)] = f
	// The fixes of a text that has changed are made again, rather than refused:
	// a client that saves several files sends the change of one while it waits
	// for the fixes of another.
	var start func()
	start = func() {
		docs, others := s.documentsOf(m)
		f.known = maps.Clone(docs)
		maps.Copy(f.known, others)
		if f.asked == nil {
			f.asked = f.known
		}
		running, stop := context.WithCancel(ctx)
		f.stop = stop
		run, trusted, encoding := s.Fix, s.trusted, s.encoding
		r := FixRequest{Request: Request{Dir: m.dir, Warn: s.warner(running, m)}, Finding: finding}
		go func() {
			res, err := &FixResult{}, error(nil)
			var changes []textChange
			if unchecked, _, linked := r.prepare(trusted, docs, others); unchecked != "" {
				res.Refused = unchecked
			} else if slices.Contains(linked, path) {
				res.Refused = "its directory is a link now, which golyze does not follow"
			} else {
				r.File = moved(path, m.dir, r.Dir)
				if finding != nil {
					at := *finding
					at.File = r.File
					r.Finding = &at
				}
				if res, err = run(running, r); err == nil {
					for _, file := range res.Files {
						file.Name = moved(file.Name, r.Dir, m.dir)
						changes = append(changes, changeOf(file, encoding))
					}
				}
			}
			s.events <- func() {
				ended, stopped := ctx.Err() != nil, running.Err() != nil
				stop()
				edited := func(path string) bool { return s.edited(path, f.asked) }
				var edit *workspaceEdit
				switch {
				case f.outdated || !ended && (edited(f.file) || slices.ContainsFunc(changes, func(c textChange) bool { return edited(c.path) })):
					res, err = nil, errOutdated
				case ended:
				case stopped || s.changedSince(f.dir, f.known):
					start()
					return
				case err == nil:
					edit, err = s.editOf(changes)
				}
				cancel()
				delete(s.fixing, string(id))
				if ended && !f.outdated {
					s.respond(id, nil, &responseError{requestCancelled, "the request was cancelled"})
					return
				}
				result, err := answer(edit, res, err)
				s.respond(id, result, err)
			}
		}()
	}
	start()
}

// edited reports whether a file that was open then has another text now, in the
// editor or, once closed, on disk.
func (s *server) edited(path string, then map[string]document) bool {
	was, ok := then[path]
	if !ok {
		return false
	}
	if now, open := s.docs[path]; open {
		return !bytes.Equal(now.text, was.text)
	}
	return !onDisk(path, was.text)
}

// endOutdated ends the fixes for a file that has changed, and has those made
// again that read another file that has.
func (s *server) endOutdated() {
	for _, f := range s.fixing {
		switch {
		case f.outdated || !s.changedSince(f.dir, f.known):
		case s.edited(f.file, f.asked):
			f.outdated = true
			f.cancel()
		default:
			f.stop()
		}
	}
}

// changedSince reports whether a check of the module in dir would read another
// text than one that began when the open files were those of known: in this
// module, or in a trusted one that it depends on.
func (s *server) changedSince(dir string, known map[string]document) bool {
	others := map[string]bool{}
	own := func(path string) bool {
		root := load.ModuleRoot(filepath.Dir(path))
		if real, ok := trusts(s.trusted, root); ok {
			others[real] = true
		}
		return root == dir
	}
	for path, was := range known {
		now, open := s.docs[path]
		if same := open && bytes.Equal(now.text, was.text) || !open && onDisk(path, was.text); !same && own(path) {
			return true
		}
	}
	for path, now := range s.docs {
		if _, ok := known[path]; !ok && !onDisk(path, now.text) && own(path) {
			return true
		}
	}
	if len(others) == 0 {
		return false
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return true
	}
	deps := dependencies(real, realTexts(s.docs), map[string][]string{})
	return slices.ContainsFunc(slices.Collect(maps.Keys(others)), func(root string) bool { return deps[root] })
}

// textChange is what fixes change in a file with the text before.
type textChange struct {
	path   string
	before []byte
	edits  []textEdit
}

func changeOf(f fix.File, encoding string) textChange {
	before, after := bytes.TrimPrefix(f.Before, byteOrderMark), bytes.TrimPrefix(f.After, byteOrderMark)
	return textChange{f.Name, before, textEdits(before, after, encoding)}
}

// editOf returns the edit for the documents as they are, or nil without changes.
func (s *server) editOf(changes []textChange) (*workspaceEdit, error) {
	if len(changes) == 0 {
		return nil, nil
	}
	edit := &workspaceEdit{}
	for _, c := range changes {
		doc, open := s.docs[c.path]
		if open && !bytes.Equal(bytes.TrimPrefix(doc.text, byteOrderMark), c.before) || !open && !onDisk(c.path, c.before) {
			return nil, errOutdated
		}
		e := documentEdit{Edits: make([]any, len(c.edits))}
		for i := range c.edits {
			e.Edits[i] = c.edits[i]
		}
		e.TextDocument.URI, e.TextDocument.Version = s.uriFor(c.path), doc.version
		edit.DocumentChanges = append(edit.DocumentChanges, e)
	}
	return edit, nil
}

// textEdits returns the edits that turn a text into another. Lines that stay are
// left alone, and of the others only what differs is replaced, so that the editor
// keeps its cursor and marks in place.
func textEdits(before, after []byte, encoding string) []textEdit {
	a, b := bytes.SplitAfter(before, []byte("\n")), bytes.SplitAfter(after, []byte("\n"))
	ids := map[string]int{}
	number := func(lines [][]byte) []int {
		out := make([]int, len(lines))
		for i, line := range lines {
			id, ok := ids[string(line)]
			if !ok {
				id = len(ids)
				ids[string(line)] = id
			}
			out[i] = id
		}
		return out
	}
	to := slices.Repeat([]int{-1}, len(a))
	pairLines(number(a), number(b), to)
	out := []textEdit{}
	from, i, j := 0, 0, 0 // where the lines since the last one that stays begin
	at := 0
	for k := 0; k <= len(a); k++ {
		next := len(b)
		if k < len(a) {
			next = to[k]
		}
		if next >= 0 {
			if was, now := before[from:at], bytes.Join(b[j:next], nil); i < k || j < next {
				start, end := differing(was, now)
				out = append(out, textEdit{
					textRange{positionAt(before, from+start, encoding), positionAt(before, at-end, encoding)},
					string(now[start : len(now)-end]),
				})
			}
			i, j = k+1, next+1
		}
		if k < len(a) {
			at += len(a[k])
			if next >= 0 {
				from = at
			}
		}
	}
	return out
}

// differing returns the lengths of what two texts have in common at the start and
// at the end, without a part of a character or of a line's end.
func differing(a, b []byte) (start, end int) {
	short := min(len(a), len(b))
	for start < short && a[start] == b[start] {
		start++
	}
	inside := func(text []byte, at int) bool {
		return at < len(text) && (!utf8.RuneStart(text[at]) || at > 0 && text[at] == '\n' && text[at-1] == '\r')
	}
	for start > 0 && (inside(a, start) || inside(b, start)) {
		start--
	}
	for end < short-start && a[len(a)-1-end] == b[len(b)-1-end] {
		end++
	}
	for end > 0 && (inside(a, len(a)-end) || inside(b, len(b)-end)) {
		end--
	}
	return start, end
}

func positionAt(text []byte, offset int, encoding string) position {
	line := bytes.LastIndexByte(text[:offset], '\n') + 1
	return position{bytes.Count(text[:line], []byte("\n")), units(text[line:offset], encoding)}
}
