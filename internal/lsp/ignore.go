package lsp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/golyze/golyze/internal/fix"
	"github.com/golyze/golyze/internal/suppress"
)

// ignoreActions returns the actions that add a //golyze:ignore for the findings
// that the client asks about, one for each rule on a line. Unlike a fix, one can
// be added after an edit too, where the finding is now.
func (s *server) ignoreActions(m *module, path string, p codeActionParams) []codeAction {
	doc := s.docs[path]
	if !isGo(path) {
		return nil
	}
	var out []codeAction
	var spots *suppress.Spots
	for i, d := range m.files[path].in(doc.text) {
		was := m.files[path].diagnostics[i]
		if !d.canIgnore || !p.touches(d) && !p.names(d) && !p.names(was) {
			continue
		}
		at := choice{Finding: Finding{File: path, Line: d.Range.Start.Line + 1, Rule: d.Code}, Ignore: true, Version: doc.version}
		if j := slices.IndexFunc(out, func(a codeAction) bool { return a.Data.Finding == at.Finding }); j >= 0 {
			out[j].Diagnostics = append(out[j].Diagnostics, d)
			continue
		}
		if spots == nil {
			if spots = suppress.ReadSpots(doc.text); spots == nil {
				return nil
			}
		}
		if _, ok := spots.For(d.Code, at.Line); ok {
			out = append(out, codeAction{Title: "Add //golyze:ignore " + d.Code, Kind: quickFix, Diagnostics: []diagnostic{d}, Data: &at})
		}
	}
	return out
}

// resolveIgnore gives an action of ignoreActions its edit.
func (s *server) resolveIgnore(action json.RawMessage, at choice) (any, error) {
	doc, open := s.docs[at.File]
	same := doc.version == at.Version || doc.version != nil && at.Version != nil && *doc.version == *at.Version
	var spot suppress.Spot
	ok := false
	if open && same {
		spot, ok = suppress.ReadSpots(doc.text).For(at.Rule, at.Line)
	}
	if !ok {
		s.warn(fmt.Sprintf("golyze did not add a comment for %s: the text changed since the action was offered", at.Rule))
		return action, nil
	}
	e := documentEdit{Edits: ignoreEdits(bytes.TrimPrefix(doc.text, byteOrderMark), spot, at.Rule, s.encoding, s.snippets)}
	e.TextDocument.URI, e.TextDocument.Version = s.uriFor(at.File), doc.version
	return withEdit(action, &workspaceEdit{DocumentChanges: []documentEdit{e}})
}

// ignoreEdits returns the edits that add a //golyze:ignore for a rule. In a
// snippet, the cursor goes to where the reason belongs.
func ignoreEdits(text []byte, at suppress.Spot, rule, encoding string, snippet bool) []any {
	// The mark finds the comment again: gofmt can move it.
	mark := "\uE000"
	for bytes.Contains(text, []byte(mark)) {
		mark += "\uE000"
	}
	after := fix.Formatted(text, at.Insert(text, "//golyze:ignore "+rule+" "+mark))
	before, now := bytes.SplitAfter(text, []byte("\n")), bytes.SplitAfter(after, []byte("\n"))
	marked := slices.IndexFunc(now, func(line []byte) bool { return bytes.Contains(line, []byte(mark)) })
	added := len(now) - len(before) // the comment, and a line that gofmt puts between it and a text
	below := marked + 1 - added     // in before
	top := 0
	for top < marked && top < below && bytes.Equal(before[top], now[top]) {
		top++
	}

	offset := len(bytes.Join(before[:top], nil))
	was, is := bytes.Join(before[top:below], nil), bytes.Join(now[top:marked+1], nil)
	start, end := differing(was, is)
	if snippet {
		// VS Code turns spaces at the start of the snippet into tabs, and indents its
		// later lines as far as the line that it starts in.
		start = len(bytes.TrimRight(is[:start], " \t"))
		_, size := utf8.DecodeLastRune(is[:start])
		start -= size
		if bytes.Count(is, []byte("\n")) > 1 {
			start = 0
		}
	}
	place := func(from, to int) textRange {
		return textRange{positionAt(text, from, encoding), positionAt(text, to, encoding)}
	}
	in, comment := place(offset+start, offset+len(was)-end), string(is[start:len(is)-end])
	var out []any
	if snippet {
		comment = strings.NewReplacer(`\`, `\\`, "$", `\$`, "}", `\}`, mark, "$0").Replace(comment)
		out = append(out, snippetEdit{in, snippetText{"snippet", comment}})
	} else {
		out = append(out, textEdit{in, strings.Replace(comment, " "+mark, "", 1)})
	}
	offset += len(was)
	for i, was := range before[below:] {
		if is := now[marked+1+i]; !bytes.Equal(was, is) {
			start, end := differing(was, is)
			out = append(out, textEdit{place(offset+start, offset+len(was)-end), string(is[start : len(is)-end])})
		}
		offset += len(was)
	}
	return out
}
